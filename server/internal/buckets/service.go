package buckets

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/flexibuckets/flexibuckets/server/internal/audit"
	"github.com/flexibuckets/flexibuckets/server/internal/crypto"
	"github.com/flexibuckets/flexibuckets/server/internal/ids"
	"github.com/flexibuckets/flexibuckets/server/internal/s3x"
)

var (
	ErrForbidden = errors.New("buckets: only the bucket owner can do that")
	ErrLimit     = errors.New("buckets: bucket limit reached")
)

type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

// S3 is the provider access the service needs; tests swap in a fake.
type S3 interface {
	Verify(ctx context.Context, c s3x.Conn) (hasObjects bool, err error)
	Usage(ctx context.Context, c s3x.Conn) (s3x.Usage, error)
	SetCORS(ctx context.Context, c s3x.Conn, origins []string) error
}

// corsMerger is implemented by S3 clients that can add origins to the
// bucket's rule; others fall back to SetCORS.
type corsMerger interface {
	MergeCORS(ctx context.Context, c s3x.Conn, add []string) ([]string, error)
}

type liveS3 struct{}

func (liveS3) Verify(ctx context.Context, c s3x.Conn) (bool, error) { return s3x.Verify(ctx, c) }
func (liveS3) Usage(ctx context.Context, c s3x.Conn) (s3x.Usage, error) {
	return s3x.MeasureUsage(ctx, c, 100_000, 20*time.Second)
}
func (liveS3) SetCORS(ctx context.Context, c s3x.Conn, origins []string) error {
	return s3x.SetCORS(ctx, c, origins)
}

func (liveS3) MergeCORS(ctx context.Context, c s3x.Conn, add []string) ([]string, error) {
	return s3x.MergeCORS(ctx, c, add)
}

// LiveS3 talks to real providers.
func LiveS3() S3 { return liveS3{} }

// Actor is who is acting, for access checks and the audit log.
type Actor struct {
	UserID    string
	IP        string
	UserAgent string
}

type Service struct {
	store  Store
	s3     S3
	cipher *crypto.Cipher
	audit  audit.Logger
	log    *slog.Logger
	limit  int
	// corsOrigins: see Options.CORSOrigins.
	corsOrigins func() []string
}

type Options struct {
	S3     S3
	Audit  audit.Logger
	Logger *slog.Logger
	// MaxBucketsPerUser caps owned connections (v1 DEFAULT_LIMITS.buckets).
	MaxBucketsPerUser int
	// CORSOrigins, if set, gives the origins the web UI is served from; a
	// new bucket is set up to allow them, so uploads work straight away.
	CORSOrigins func() []string
}

func NewService(store Store, cipher *crypto.Cipher, o Options) *Service {
	if o.S3 == nil {
		o.S3 = LiveS3()
	}
	if o.Audit == nil {
		o.Audit = audit.Nop{}
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.MaxBucketsPerUser == 0 {
		o.MaxBucketsPerUser = 20
	}
	return &Service{store: store, s3: o.S3, cipher: cipher, audit: o.Audit, log: o.Logger, limit: o.MaxBucketsPerUser, corsOrigins: o.CORSOrigins}
}

// Access is how the user reaches a bucket.
type Access struct {
	Role       string     `json:"role"` // "owner" or "team"
	Permission Permission `json:"permission"`
}

func accessFor(r Row, userID string) (Access, bool) {
	if r.UserID == userID {
		return Access{Role: "owner", Permission: FullAccess}, true
	}
	if r.Team != nil && r.IsTeamMember {
		return Access{Role: "team", Permission: r.Team.Permission}, true
	}
	return Access{}, false
}

// View is the API shape of a bucket. It never carries keys.
type View struct {
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	Bucket        string    `json:"bucket"`
	Endpoint      string    `json:"endpoint"`
	Region        string    `json:"region"`
	Provider      string    `json:"provider,omitempty"`
	AccessKeyHint string    `json:"accessKeyHint"`
	HasObjects    *bool     `json:"hasObjects,omitempty"` // Only known when connecting.
	Access        Access    `json:"access"`
	Team          *TeamRef  `json:"team"`
	CreatedAt     time.Time `json:"createdAt"`
	UpdatedAt     time.Time `json:"updatedAt"`
}

type TeamRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func (s *Service) view(r Row, a Access) View {
	v := View{
		ID: r.ID, Name: r.Bucket, Bucket: r.Bucket, Endpoint: r.Endpoint, Region: r.Region,
		Provider: r.Provider, Access: a, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
	if r.Team != nil {
		v.Team = &TeamRef{ID: r.Team.TeamID, Name: r.Team.TeamName}
		// The team sees the name it was shared under; the owner keeps
		// seeing the bucket's own name.
		if r.Team.DisplayName != "" && a.Role != "owner" {
			v.Name = r.Team.DisplayName
		}
	}
	// Only the owner sees which key is in use.
	if a.Role == "owner" {
		if ak, err := s.cipher.Decrypt(r.AccessKeyEnc); err == nil {
			v.AccessKeyHint = hint(ak)
		}
	}
	return v
}

func hint(key string) string {
	if len(key) <= 8 {
		return strings.Repeat("•", 4)
	}
	return key[:4] + "…" + key[len(key)-4:]
}

func (s *Service) List(ctx context.Context, userID string) ([]View, error) {
	rows, err := s.store.ListForUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]View, 0, len(rows))
	for _, r := range rows {
		if a, ok := accessFor(r, userID); ok {
			out = append(out, s.view(r, a))
		}
	}
	return out, nil
}

// lookup returns the row if the user can reach it; otherwise ErrNotFound,
// so ids of other people's buckets are not confirmed.
func (s *Service) lookup(ctx context.Context, userID, id string) (Row, Access, error) {
	r, err := s.store.GetForUser(ctx, id, userID)
	if err != nil {
		return Row{}, Access{}, err
	}
	a, ok := accessFor(r, userID)
	if !ok {
		return Row{}, Access{}, ErrNotFound
	}
	return r, a, nil
}

type Detail struct {
	View
	Counts Counts `json:"counts"`
}

func (s *Service) Get(ctx context.Context, userID, id string) (Detail, error) {
	r, a, err := s.lookup(ctx, userID, id)
	if err != nil {
		return Detail{}, err
	}
	c, err := s.store.Counts(ctx, id)
	if err != nil {
		return Detail{}, err
	}
	return Detail{View: s.view(r, a), Counts: c}, nil
}

// Conn returns decrypted connection details if the user has at least need.
// Later file, folder and share code uses this as its single access check.
func (s *Service) Conn(ctx context.Context, userID, id string, need Permission) (s3x.Conn, View, error) {
	r, a, err := s.lookup(ctx, userID, id)
	if err != nil {
		return s3x.Conn{}, View{}, err
	}
	if !allows(a.Permission, need) {
		return s3x.Conn{}, View{}, ErrForbidden
	}
	c, err := s.conn(r.Credential)
	return c, s.view(r, a), err
}

func allows(have, need Permission) bool {
	rank := map[Permission]int{ReadOnly: 1, ReadWrite: 2, FullAccess: 3}
	return rank[have] >= rank[need] && rank[need] > 0
}

func (s *Service) conn(c Credential) (s3x.Conn, error) {
	ak, err := s.cipher.Decrypt(c.AccessKeyEnc)
	if err != nil {
		return s3x.Conn{}, fmt.Errorf("decrypt access key for %s: %w", c.ID, err)
	}
	sk, err := s.cipher.Decrypt(c.SecretKeyEnc)
	if err != nil {
		return s3x.Conn{}, fmt.Errorf("decrypt secret key for %s: %w", c.ID, err)
	}
	return s3x.Conn{Endpoint: c.Endpoint, Region: c.Region, Bucket: c.Bucket, AccessKey: ak, SecretKey: sk}, nil
}

// Input is a new connection as the user typed it.
type Input struct {
	Bucket    string `json:"bucket"`
	Endpoint  string `json:"endpoint"`
	Region    string `json:"region"`
	Provider  string `json:"provider"`
	AccessKey string `json:"accessKey"`
	SecretKey string `json:"secretKey"`
}

func (in Input) normalise() (Input, error) {
	in.Bucket = strings.TrimSpace(in.Bucket)
	in.AccessKey = strings.TrimSpace(in.AccessKey)
	in.SecretKey = strings.TrimSpace(in.SecretKey)
	in.Provider = strings.ToUpper(strings.TrimSpace(in.Provider))
	if !s3x.ValidBucketName(in.Bucket) {
		return in, &ValidationError{"Enter a valid bucket name"}
	}
	ep, err := s3x.NormaliseEndpoint(in.Endpoint)
	if err != nil {
		return in, &ValidationError{err.Error()}
	}
	in.Endpoint = ep
	if in.Region, err = s3x.NormaliseRegion(in.Region); err != nil {
		return in, &ValidationError{err.Error()}
	}
	if in.Provider != "" && !slices.Contains(Providers, in.Provider) {
		return in, &ValidationError{"Unknown provider. Leave it empty for any other S3-compatible service."}
	}
	for name, k := range map[string]string{"Access key": in.AccessKey, "Secret key": in.SecretKey} {
		if k == "" || len(k) > 1024 || strings.ContainsAny(k, " \t\r\n") {
			return in, &ValidationError{name + " is required and cannot contain spaces"}
		}
	}
	return in, nil
}

func (in Input) conn() s3x.Conn {
	return s3x.Conn{Endpoint: in.Endpoint, Region: in.Region, Bucket: in.Bucket, AccessKey: in.AccessKey, SecretKey: in.SecretKey}
}

// Verify checks a connection without saving it.
func (s *Service) Verify(ctx context.Context, in Input) error {
	in, err := in.normalise()
	if err != nil {
		return err
	}
	_, err = s.s3.Verify(ctx, in.conn())
	return err
}

// Create verifies and stores a new connection owned by the actor.
func (s *Service) Create(ctx context.Context, act Actor, in Input) (View, CORSResult, error) {
	in, err := in.normalise()
	if err != nil {
		return View{}, CORSResult{}, err
	}
	n, err := s.store.CountOwned(ctx, act.UserID)
	if err != nil {
		return View{}, CORSResult{}, err
	}
	if n >= s.limit {
		return View{}, CORSResult{}, ErrLimit
	}
	hasObjects, err := s.s3.Verify(ctx, in.conn())
	if err != nil {
		return View{}, CORSResult{}, err
	}
	c := Credential{ID: ids.New(), UserID: act.UserID, Bucket: in.Bucket, Region: in.Region, Provider: in.Provider, Endpoint: in.Endpoint}
	if err := s.seal(&c, in.AccessKey, in.SecretKey); err != nil {
		return View{}, CORSResult{}, err
	}
	c, err = s.store.Insert(ctx, c)
	if err != nil {
		return View{}, CORSResult{}, err
	}
	s.audit.Log(ctx, s.entry(act, "BUCKET_ADD", c, map[string]any{"endpoint": c.Endpoint, "region": c.Region, "provider": c.Provider}))
	cors := CORSResult{Reason: noOriginsReason}
	if slices.Contains(noCORSProviders, c.Provider) {
		cors.Reason = noCORSReason
	} else if s.corsOrigins != nil {
		if origins := s.corsOrigins(); len(origins) > 0 {
			// The bucket is connected either way, and CORS can be set again
			// from its settings, so a failure is reported, not returned.
			res := s.mergeCORS(ctx, c, origins, "bucket added")
			cors = CORSResult{Applied: res.Applied, Origins: res.Origins, Reason: res.Error}
			if res.Error != "" && !res.Skipped {
				s.log.Warn("could not set CORS on a new bucket", "bucket", c.Bucket, "err", res.Error)
			}
		}
	}
	owner := Access{Role: "owner", Permission: FullAccess}
	v := s.view(Row{Credential: c}, owner)
	v.HasObjects = &hasObjects
	return v, cors, nil
}

func (s *Service) seal(c *Credential, accessKey, secretKey string) error {
	var err error
	if c.AccessKeyEnc, err = s.cipher.Encrypt(accessKey); err != nil {
		return err
	}
	if c.SecretKeyEnc, err = s.cipher.Encrypt(secretKey); err != nil {
		return err
	}
	c.Hash = crypto.CredentialHash(c.Bucket, accessKey, secretKey)
	return nil
}

// Patch changes connection details. Nil fields are kept. The bucket name
// can't change: stored file keys belong to that bucket.
type Patch struct {
	Endpoint  *string `json:"endpoint"`
	Region    *string `json:"region"`
	Provider  *string `json:"provider"`
	AccessKey *string `json:"accessKey"`
	SecretKey *string `json:"secretKey"`
}

func (s *Service) Update(ctx context.Context, act Actor, id string, p Patch) (View, error) {
	r, a, err := s.lookup(ctx, act.UserID, id)
	if err != nil {
		return View{}, err
	}
	if a.Role != "owner" {
		return View{}, ErrForbidden
	}
	cur, err := s.conn(r.Credential)
	if err != nil {
		return View{}, err
	}
	in := Input{Bucket: r.Bucket, Endpoint: r.Endpoint, Region: r.Region, Provider: r.Provider, AccessKey: cur.AccessKey, SecretKey: cur.SecretKey}
	set := func(dst *string, src *string) {
		if src != nil {
			*dst = *src
		}
	}
	set(&in.Endpoint, p.Endpoint)
	set(&in.Region, p.Region)
	set(&in.Provider, p.Provider)
	set(&in.AccessKey, p.AccessKey)
	set(&in.SecretKey, p.SecretKey)
	if in, err = in.normalise(); err != nil {
		return View{}, err
	}
	if _, err := s.s3.Verify(ctx, in.conn()); err != nil {
		return View{}, err
	}
	c := r.Credential
	c.Endpoint, c.Region, c.Provider = in.Endpoint, in.Region, in.Provider
	if err := s.seal(&c, in.AccessKey, in.SecretKey); err != nil {
		return View{}, err
	}
	c, err = s.store.Update(ctx, c)
	if err != nil {
		return View{}, err
	}
	changed := []string{}
	for name, v := range map[string]*string{"endpoint": p.Endpoint, "region": p.Region, "provider": p.Provider, "accessKey": p.AccessKey, "secretKey": p.SecretKey} {
		if v != nil {
			changed = append(changed, name)
		}
	}
	slices.Sort(changed)
	s.audit.Log(ctx, s.entry(act, "BUCKET_UPDATE", c, map[string]any{"changed": changed}))
	r.Credential = c
	return s.view(r, a), nil
}

// Delete disconnects a bucket: FlexiBuckets forgets it, its file and folder
// records, shares, team share and public upload links. The objects in the
// bucket are left alone.
func (s *Service) Delete(ctx context.Context, act Actor, id string) error {
	r, a, err := s.lookup(ctx, act.UserID, id)
	if err != nil {
		return err
	}
	if a.Role != "owner" {
		return ErrForbidden
	}
	if err := s.store.Delete(ctx, id); err != nil {
		return err
	}
	s.audit.Log(ctx, s.entry(act, "BUCKET_DELETE", r.Credential, nil))
	return nil
}

// Providers whose S3 API has no PutBucketCors; CORS is set in their own console.
var noCORSProviders = []string{"STORJ", "IDRIVE", "BACKBLAZE"}

const noCORSReason = "This provider does not support setting CORS through the S3 API. Set it in the provider's console."

const noOriginsReason = "No address to allow yet. Set the instance domain or PUBLIC_URL."

type CORSResult struct {
	Applied bool     `json:"applied"`
	Origins []string `json:"origins,omitempty"`
	Reason  string   `json:"reason,omitempty"`
}

// ConfigureCORS lets the given web origins talk to the bucket directly.
func (s *Service) ConfigureCORS(ctx context.Context, act Actor, id string, origins []string) (CORSResult, error) {
	r, a, err := s.lookup(ctx, act.UserID, id)
	if err != nil {
		return CORSResult{}, err
	}
	if a.Role != "owner" {
		return CORSResult{}, ErrForbidden
	}
	clean, err := cleanOrigins(origins)
	if err != nil {
		return CORSResult{}, err
	}
	if slices.Contains(noCORSProviders, r.Provider) {
		return CORSResult{Applied: false, Reason: noCORSReason}, nil
	}
	c, err := s.conn(r.Credential)
	if err != nil {
		return CORSResult{}, err
	}
	if err := s.s3.SetCORS(ctx, c, clean); err != nil {
		return CORSResult{}, err
	}
	s.audit.Log(ctx, s.entry(act, "BUCKET_CORS_UPDATE", r.Credential, map[string]any{"origins": clean}))
	return CORSResult{Applied: true, Origins: clean}, nil
}

// CORSSync is what happened to one bucket when its CORS rule was updated.
type CORSSync struct {
	BucketID string   `json:"bucketId"`
	Bucket   string   `json:"bucket"`
	UserID   string   `json:"userId"`
	Applied  bool     `json:"applied"`
	Skipped  bool     `json:"skipped,omitempty"` // the provider has no CORS API
	Origins  []string `json:"origins,omitempty"`
	Error    string   `json:"error,omitempty"`
}

// SyncCORS adds origins to every bucket's CORS rule (keeping the origins
// each already allows), a few buckets at a time. Used when the domain
// changes, so uploads from the new address work and old pages keep working.
func (s *Service) SyncCORS(ctx context.Context, origins []string, reason string) ([]CORSSync, error) {
	clean, err := cleanOrigins(origins)
	if err != nil {
		return nil, err
	}
	all, err := s.store.ListAll(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]CORSSync, len(all))
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for i, c := range all {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			out[i] = s.mergeCORS(ctx, c, clean, reason)
		}()
	}
	wg.Wait()
	return out, nil
}

func (s *Service) mergeCORS(ctx context.Context, c Credential, origins []string, reason string) CORSSync {
	res := CORSSync{BucketID: c.ID, Bucket: c.Bucket, UserID: c.UserID}
	if slices.Contains(noCORSProviders, c.Provider) {
		res.Skipped, res.Error = true, noCORSReason
		return res
	}
	conn, err := s.conn(c)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	if m, ok := s.s3.(corsMerger); ok {
		res.Origins, err = m.MergeCORS(ctx, conn, origins)
	} else {
		res.Origins, err = origins, s.s3.SetCORS(ctx, conn, origins)
	}
	if err != nil {
		res.Error = err.Error()
		return res
	}
	res.Applied = true
	s.audit.Log(ctx, s.entry(Actor{UserID: c.UserID}, "BUCKET_CORS_UPDATE", c, map[string]any{"origins": res.Origins, "reason": reason}))
	return res
}

func cleanOrigins(in []string) ([]string, error) {
	if len(in) == 0 || len(in) > 10 {
		return nil, &ValidationError{"Give between 1 and 10 origins"}
	}
	var out []string
	for _, o := range in {
		o = strings.TrimRight(strings.TrimSpace(o), "/")
		u, err := url.Parse(o)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.Path != "" || u.RawQuery != "" {
			return nil, &ValidationError{fmt.Sprintf("%q is not an origin like https://files.example.com", o)}
		}
		o = u.Scheme + "://" + strings.ToLower(u.Host)
		if !slices.Contains(out, o) {
			out = append(out, o)
		}
	}
	return out, nil
}

// Usage lists the bucket's objects live (capped) for a size/count figure.
func (s *Service) Usage(ctx context.Context, userID, id string) (s3x.Usage, error) {
	c, _, err := s.Conn(ctx, userID, id, ReadOnly)
	if err != nil {
		return s3x.Usage{}, err
	}
	return s.s3.Usage(ctx, c)
}

func (s *Service) entry(act Actor, action string, c Credential, details map[string]any) audit.Entry {
	return audit.Entry{
		UserID: act.UserID, Action: action, ResourceType: "bucket", ResourceID: c.ID, ResourceName: c.Bucket,
		Details: details, IP: act.IP, UserAgent: act.UserAgent,
	}
}
