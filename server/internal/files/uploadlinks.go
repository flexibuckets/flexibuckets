package files

import (
	"context"
	"encoding/json"
	"errors"
	"path"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/flexibuckets/flexibuckets/server/internal/buckets"
	"github.com/flexibuckets/flexibuckets/server/internal/s3x"
)

// Public upload links are file requests (Drive) or file drops
// (Nextcloud): anyone with the link can upload into one folder, but sees
// nothing in it. Bytes go straight to S3, as for signed-in uploads. Uploads
// never overwrite: a clashing name gets "name (1)". The link works while
// its maker can still write to the bucket.

const (
	defaultMaxFileSize = 100 << 20 // v1's default
	maxLinkFileSize    = 1<<31 - 1 // v1's column is a 32-bit integer
	defaultLinkFolder  = "public-uploads"
)

type UploadLinkInput struct {
	// Folder is a path from the bucket root ("Inbox/2026"), created as
	// needed when files arrive.
	Folder *string `json:"folder"`
	// MaxFileSize is per file, in bytes; 0 means no limit.
	MaxFileSize  *int64       `json:"maxFileSize"`
	MaxFileCount OptionalInt  `json:"maxFileCount"`
	AllowedTypes *[]string    `json:"allowedTypes"` // ".pdf", "pdf", "image/*", "image/png"
	ExpiresAt    OptionalTime `json:"expiresAt"`
	Disabled     *bool        `json:"disabled"`
}

// OptionalInt can be absent, null (no limit) or a number.
type OptionalInt struct {
	Set   bool
	Value *int
}

func (o *OptionalInt) UnmarshalJSON(b []byte) error {
	o.Set = true
	if string(b) == "null" {
		o.Value = nil
		return nil
	}
	var n int
	if err := json.Unmarshal(b, &n); err != nil {
		return err
	}
	o.Value = &n
	return nil
}

type UploadLinkView struct {
	ID           string     `json:"id"`
	Token        string     `json:"token"`
	URL          string     `json:"url"`
	BucketID     string     `json:"bucketId"`
	Bucket       string     `json:"bucket"`
	Folder       string     `json:"folder"`
	MaxFileSize  int64      `json:"maxFileSize"`
	MaxFileCount *int       `json:"maxFileCount"`
	FilesCount   int        `json:"filesReceived"`
	AllowedTypes []string   `json:"allowedTypes"`
	ExpiresAt    *time.Time `json:"expiresAt"`
	Disabled     bool       `json:"disabled"`
	Status       string     `json:"status"` // "open", "expired", "disabled", "full"
	CreatedAt    time.Time  `json:"createdAt"`
}

// UploadLinkURL is the page visitors open. v1's /upload/<token> must lead
// there too.
func (s *Service) UploadLinkURL(token string) string { return s.o.PublicURL + "/u/" + token }

func splitTypes(t *string) []string {
	out := []string{}
	if t == nil {
		return out
	}
	for _, p := range strings.Split(*t, ",") {
		if p = strings.ToLower(strings.TrimSpace(p)); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func (s *Service) linkStatus(l UploadLink) string {
	switch {
	case l.Disabled:
		return "disabled"
	case l.ExpiresAt != nil && !s.now().Before(*l.ExpiresAt):
		return "expired"
	case l.MaxFileCount != nil && l.Count >= *l.MaxFileCount:
		return "full"
	}
	return "open"
}

func (s *Service) uploadLinkView(l UploadLink) UploadLinkView {
	v := UploadLinkView{ID: l.ID, Token: l.Token, URL: s.UploadLinkURL(l.Token), BucketID: l.BucketID, Bucket: l.BucketName,
		Folder: l.Folder, MaxFileSize: l.MaxFileSize, MaxFileCount: l.MaxFileCount, FilesCount: l.Count,
		AllowedTypes: splitTypes(l.AllowedTypes), ExpiresAt: l.ExpiresAt, Disabled: l.Disabled, Status: s.linkStatus(l),
		CreatedAt: l.CreatedAt}
	if v.ExpiresAt != nil {
		t := v.ExpiresAt.UTC()
		v.ExpiresAt = &t
	}
	return v
}

// cleanFolderPath checks each segment of "a/b" like a folder name.
func cleanFolderPath(p string) ([]string, error) {
	var out []string
	for _, seg := range strings.Split(p, "/") {
		if strings.TrimSpace(seg) == "" {
			continue
		}
		n, err := CleanName(seg)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	if len(out) > 64 {
		return nil, &ValidationError{Msg: "That folder path is too deep (64 folders at most)."}
	}
	return out, nil
}

// apply validates in and writes it onto l.
func (s *Service) applyLinkInput(l *UploadLink, in UploadLinkInput) error {
	if in.Folder != nil {
		segs, err := cleanFolderPath(*in.Folder)
		if err != nil {
			return err
		}
		if len(segs) == 0 {
			segs = []string{defaultLinkFolder}
		}
		l.Folder = strings.Join(segs, "/")
	}
	if in.MaxFileSize != nil {
		if *in.MaxFileSize < 0 || *in.MaxFileSize > maxLinkFileSize {
			return &ValidationError{Msg: "maxFileSize must be 0 (no limit) up to 2147483647 bytes."}
		}
		l.MaxFileSize = *in.MaxFileSize
	}
	if in.MaxFileCount.Set {
		if in.MaxFileCount.Value != nil && *in.MaxFileCount.Value < 1 {
			return &ValidationError{Msg: "maxFileCount must be at least 1, or null for no limit."}
		}
		l.MaxFileCount = in.MaxFileCount.Value
	}
	if in.AllowedTypes != nil {
		var keep []string
		for _, t := range *in.AllowedTypes {
			t = strings.ToLower(strings.TrimSpace(t))
			if t == "" {
				continue
			}
			if strings.Contains(t, ",") || utf8.RuneCountInString(t) > 100 {
				return &ValidationError{Msg: "Each allowed type is one extension (.pdf) or media type (image/*)."}
			}
			keep = append(keep, t)
		}
		l.AllowedTypes = nil
		if len(keep) > 0 {
			j := strings.Join(keep, ",")
			l.AllowedTypes = &j
		}
	}
	if in.ExpiresAt.Set {
		if in.ExpiresAt.Value != nil && !in.ExpiresAt.Value.After(s.now()) {
			return &ValidationError{Msg: "The expiry must be in the future."}
		}
		l.ExpiresAt = in.ExpiresAt.Value
	}
	if in.Disabled != nil {
		l.Disabled = *in.Disabled
	}
	return nil
}

// CreateUploadLink makes a link into a bucket the user can write to.
func (s *Service) CreateUploadLink(ctx context.Context, act Actor, bucketID string, in UploadLinkInput) (UploadLinkView, error) {
	if _, _, err := s.conn(ctx, act.UserID, bucketID, buckets.ReadWrite); err != nil {
		return UploadLinkView{}, err
	}
	l := UploadLink{UserID: act.UserID, BucketID: bucketID, Folder: defaultLinkFolder, MaxFileSize: defaultMaxFileSize}
	if err := s.applyLinkInput(&l, in); err != nil {
		return UploadLinkView{}, err
	}
	var out UploadLink
	var err error
	for range 3 {
		l.Token = newToken()
		if out, err = s.store.CreateUploadLink(ctx, l); !errors.Is(err, ErrBusy) {
			break
		}
	}
	if err != nil {
		return UploadLinkView{}, err
	}
	return s.uploadLinkView(out), nil
}

func (s *Service) ListUploadLinks(ctx context.Context, userID string) ([]UploadLinkView, error) {
	links, err := s.store.ListUploadLinks(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]UploadLinkView, 0, len(links))
	for _, l := range links {
		out = append(out, s.uploadLinkView(l))
	}
	return out, nil
}

// ownLink loads a link its maker, or someone with full access to its
// bucket, may change.
func (s *Service) ownLink(ctx context.Context, userID, id string) (UploadLink, error) {
	l, err := s.store.GetUploadLink(ctx, id)
	if err != nil {
		return UploadLink{}, err
	}
	if l.UserID == userID {
		return l, nil
	}
	if _, _, err := s.conn(ctx, userID, l.BucketID, buckets.FullAccess); err != nil {
		return UploadLink{}, ErrNotFound
	}
	return l, nil
}

func (s *Service) UpdateUploadLink(ctx context.Context, act Actor, id string, in UploadLinkInput) (UploadLinkView, error) {
	l, err := s.ownLink(ctx, act.UserID, id)
	if err != nil {
		return UploadLinkView{}, err
	}
	if err := s.applyLinkInput(&l, in); err != nil {
		return UploadLinkView{}, err
	}
	out, err := s.store.UpdateUploadLink(ctx, l)
	if err != nil {
		return UploadLinkView{}, err
	}
	return s.uploadLinkView(out), nil
}

func (s *Service) DeleteUploadLink(ctx context.Context, act Actor, id string) error {
	if _, err := s.ownLink(ctx, act.UserID, id); err != nil {
		return err
	}
	return s.store.DeleteUploadLink(ctx, id)
}

// ---- public side ----

// PublicUploadLink is what a visitor sees: the limits, not the bucket.
type PublicUploadLink struct {
	Folder       string     `json:"folder"` // the last folder's name
	Owner        string     `json:"owner"`
	MaxFileSize  int64      `json:"maxFileSize"`
	FilesLeft    *int       `json:"filesLeft"`
	AllowedTypes []string   `json:"allowedTypes"`
	ExpiresAt    *time.Time `json:"expiresAt"`
}

// openLink resolves a token to a link that is taking files, and the
// maker's write access to its bucket.
func (s *Service) openLink(ctx context.Context, token string) (UploadLink, s3x.Conn, buckets.View, error) {
	if !tokenRe.MatchString(token) {
		return UploadLink{}, s3x.Conn{}, buckets.View{}, ErrNotFound
	}
	l, err := s.store.UploadLinkByToken(ctx, token)
	if err != nil {
		return UploadLink{}, s3x.Conn{}, buckets.View{}, err
	}
	switch s.linkStatus(l) {
	case "disabled", "expired":
		return UploadLink{}, s3x.Conn{}, buckets.View{}, ErrExpired
	case "full":
		return UploadLink{}, s3x.Conn{}, buckets.View{}, ErrLinkFull
	}
	c, v, err := s.conn(ctx, l.UserID, l.BucketID, buckets.ReadWrite)
	if errors.Is(err, ErrForbidden) {
		err = ErrNotFound
	}
	return l, c, v, err
}

func (s *Service) OpenUploadLink(ctx context.Context, token string) (PublicUploadLink, error) {
	l, _, _, err := s.openLink(ctx, token)
	if err != nil {
		return PublicUploadLink{}, err
	}
	p := PublicUploadLink{Folder: path.Base(l.Folder), Owner: l.OwnerName, MaxFileSize: l.MaxFileSize,
		AllowedTypes: splitTypes(l.AllowedTypes), ExpiresAt: s.uploadLinkView(l).ExpiresAt}
	if l.MaxFileCount != nil {
		left := max(*l.MaxFileCount-l.Count-l.Pending, 0)
		p.FilesLeft = &left
	}
	return p, nil
}

// typeAllowed applies the link's list: extensions (".pdf" or "pdf"),
// media types ("image/png"), or families ("image/*", or v1's bare "image").
func typeAllowed(allowed []string, name, contentType string) bool {
	if len(allowed) == 0 {
		return true
	}
	ext := strings.TrimPrefix(strings.ToLower(path.Ext(name)), ".")
	ct := strings.ToLower(strings.TrimSpace(strings.Split(contentType, ";")[0]))
	family, _, _ := strings.Cut(ct, "/")
	for _, a := range allowed {
		switch {
		case strings.HasSuffix(a, "/*"):
			if family == strings.TrimSuffix(a, "/*") {
				return true
			}
		case strings.Contains(a, "/"):
			if ct == a {
				return true
			}
		default:
			a = strings.TrimPrefix(a, ".")
			if ext == a || family == a {
				return true
			}
		}
	}
	return false
}

// PublicUploadInput is what a visitor sends to start an upload.
type PublicUploadInput struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
	Type string `json:"type"`
}

// PublicUpload is an upload through a link, without the bucket's details.
type PublicUpload struct {
	ID           string     `json:"id"`
	Name         string     `json:"name"`
	Size         int64      `json:"size"`
	Mode         string     `json:"mode"`
	PartSize     int64      `json:"partSize,omitempty"`
	PartCount    int        `json:"partCount,omitempty"`
	URL          string     `json:"url,omitempty"`
	Parts        []PartURL  `json:"parts,omitempty"`
	Uploaded     []s3x.Part `json:"uploaded,omitempty"`
	URLExpiresAt time.Time  `json:"urlExpiresAt"`
	ExpiresAt    time.Time  `json:"expiresAt"`
}

func publicUpload(u Upload) PublicUpload {
	return PublicUpload{ID: u.ID, Name: u.Name, Size: u.Size, Mode: u.Mode, PartSize: u.PartSize, PartCount: u.PartCount,
		URL: u.URL, Parts: u.Parts, Uploaded: u.Uploaded, URLExpiresAt: u.URLExpiresAt, ExpiresAt: u.ExpiresAt}
}

// StartPublicUpload starts an upload through a link. It is recorded as the
// link maker's, in the link's folder.
func (s *Service) StartPublicUpload(ctx context.Context, token, ip string, in PublicUploadInput) (PublicUpload, error) {
	l, c, v, err := s.openLink(ctx, token)
	if err != nil {
		return PublicUpload{}, err
	}
	name, err := CleanName(in.Name)
	if err != nil {
		return PublicUpload{}, err
	}
	ct, err := cleanType(in.Type, name)
	if err != nil {
		return PublicUpload{}, err
	}
	switch {
	case in.Size < 0:
		return PublicUpload{}, &ValidationError{Msg: "Size must be 0 or more."}
	case l.MaxFileSize > 0 && in.Size > l.MaxFileSize:
		return PublicUpload{}, &TooLargeError{Max: l.MaxFileSize}
	case in.Size > s3x.MaxObject:
		return PublicUpload{}, &ValidationError{Msg: "Files can be 5 TiB at most."}
	}
	if !typeAllowed(splitTypes(l.AllowedTypes), name, ct) {
		return PublicUpload{}, &ValidationError{Msg: "This link doesn't accept that kind of file."}
	}
	segs, err := cleanFolderPath(l.Folder)
	if err != nil || len(segs) == 0 {
		segs = []string{defaultLinkFolder}
	}
	folder, _, err := s.store.EnsurePath(ctx, l.BucketID, l.UserID, nil, segs)
	if err != nil {
		return PublicUpload{}, err
	}
	act := Actor{UserID: l.UserID, IP: ip}
	u, err := s.startUpload(ctx, act, c, v, l.BucketID, name, ct,
		UploadInput{FolderID: &folder.ID, Size: in.Size, OnConflict: ConflictRename}, l.ID)
	if err != nil {
		return PublicUpload{}, err
	}
	return publicUpload(u), nil
}

// publicSession loads an upload started through this link.
func (s *Service) publicSession(ctx context.Context, token, id string) (UploadLink, Session, s3x.Conn, buckets.View, error) {
	l, c, v, err := s.openLink(ctx, token)
	if errors.Is(err, ErrLinkFull) && l.ID == "" {
		// Full links still finish uploads already under way.
		l, err = s.store.UploadLinkByToken(ctx, token)
		if err == nil {
			c, v, err = s.conn(ctx, l.UserID, l.BucketID, buckets.ReadWrite)
		}
	}
	if err != nil {
		return UploadLink{}, Session{}, s3x.Conn{}, buckets.View{}, err
	}
	ss, err := s.store.GetSession(ctx, id)
	if err != nil || ss.LinkID != l.ID || s.now().After(ss.ExpiresAt) {
		return UploadLink{}, Session{}, s3x.Conn{}, buckets.View{}, ErrNotFound
	}
	return l, ss, c, v, nil
}

func (s *Service) SignPublicParts(ctx context.Context, token, id string, parts []int) (PublicUpload, error) {
	if len(parts) > 500 {
		return PublicUpload{}, &ValidationError{Msg: "Ask for 500 parts at most per call."}
	}
	_, ss, c, _, err := s.publicSession(ctx, token, id)
	if err != nil {
		return PublicUpload{}, err
	}
	u := s.view(ss)
	if err := s.sign(ctx, c, ss, &u, parts); err != nil {
		return PublicUpload{}, err
	}
	return publicUpload(u), nil
}

func (s *Service) PublicUploadStatus(ctx context.Context, token, id string) (PublicUpload, error) {
	_, ss, c, _, err := s.publicSession(ctx, token, id)
	if err != nil {
		return PublicUpload{}, err
	}
	u := s.view(ss)
	if ss.MultipartID != "" {
		if u.Uploaded, err = s.s3.ListParts(ctx, c, ss.Key, ss.MultipartID); err != nil {
			return PublicUpload{}, err
		}
		if u.Uploaded == nil {
			u.Uploaded = []s3x.Part{}
		}
	}
	return publicUpload(u), nil
}

// ReceivedFile is what a visitor learns about a finished upload.
type ReceivedFile struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

func (s *Service) CompletePublicUpload(ctx context.Context, token, id, ip string) (ReceivedFile, error) {
	l, ss, c, v, err := s.publicSession(ctx, token, id)
	if err != nil {
		return ReceivedFile{}, err
	}
	f, err := s.complete(ctx, Actor{UserID: l.UserID, IP: ip}, c, v, ss, l.MaxFileSize, "PUBLIC_UPLOAD_RECEIVED")
	if err != nil {
		return ReceivedFile{}, err
	}
	return ReceivedFile{Name: f.Name, Size: f.Size}, nil
}

func (s *Service) AbortPublicUpload(ctx context.Context, token, id string) error {
	_, ss, c, _, err := s.publicSession(ctx, token, id)
	if err != nil {
		return err
	}
	if ss.MultipartID != "" {
		if err := s.s3.AbortMultipart(ctx, c, ss.Key, ss.MultipartID); err != nil {
			return err
		}
	}
	return s.store.DeleteSession(ctx, ss.ID)
}
