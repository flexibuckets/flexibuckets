package buckets_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/flexibuckets/flexibuckets/server/internal/audit"
	"github.com/flexibuckets/flexibuckets/server/internal/auth"
	"github.com/flexibuckets/flexibuckets/server/internal/buckets"
	"github.com/flexibuckets/flexibuckets/server/internal/crypto"
	"github.com/flexibuckets/flexibuckets/server/internal/s3x"
	"github.com/flexibuckets/flexibuckets/server/internal/server"
)

// ---- fakes ----

type fakeStore struct {
	mu      sync.Mutex
	creds   map[string]buckets.Credential
	teams   map[string]*buckets.TeamShare // credID -> share
	members map[string][]string           // teamID -> userIDs
	deleted []string
}

func newStore() *fakeStore {
	return &fakeStore{creds: map[string]buckets.Credential{}, teams: map[string]*buckets.TeamShare{}, members: map[string][]string{}}
}

func (f *fakeStore) row(c buckets.Credential, userID string) buckets.Row {
	r := buckets.Row{Credential: c, Team: f.teams[c.ID]}
	if r.Team != nil {
		r.IsTeamMember = slices.Contains(f.members[r.Team.TeamID], userID)
	}
	return r
}

func (f *fakeStore) ListForUser(_ context.Context, userID string) ([]buckets.Row, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []buckets.Row
	for _, c := range f.creds {
		r := f.row(c, userID)
		if c.UserID == userID || r.IsTeamMember {
			out = append(out, r)
		}
	}
	slices.SortFunc(out, func(a, b buckets.Row) int { return strings.Compare(a.ID, b.ID) })
	return out, nil
}

func (f *fakeStore) GetForUser(_ context.Context, id, userID string) (buckets.Row, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, ok := f.creds[id]
	if !ok {
		return buckets.Row{}, buckets.ErrNotFound
	}
	return f.row(c, userID), nil
}

func (f *fakeStore) CountOwned(_ context.Context, userID string) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.creds {
		if c.UserID == userID {
			n++
		}
	}
	return n, nil
}

func (f *fakeStore) Insert(_ context.Context, c buckets.Credential) (buckets.Credential, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, o := range f.creds {
		if o.Hash == c.Hash {
			return buckets.Credential{}, buckets.ErrDuplicate
		}
	}
	c.CreatedAt, c.UpdatedAt = time.Now(), time.Now()
	f.creds[c.ID] = c
	return c, nil
}

func (f *fakeStore) Update(_ context.Context, c buckets.Credential) (buckets.Credential, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for id, o := range f.creds {
		if id != c.ID && o.Hash == c.Hash {
			return buckets.Credential{}, buckets.ErrDuplicate
		}
	}
	f.creds[c.ID] = c
	return c, nil
}

func (f *fakeStore) Delete(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.creds[id]; !ok {
		return buckets.ErrNotFound
	}
	delete(f.creds, id)
	f.deleted = append(f.deleted, id)
	return nil
}

func (f *fakeStore) ListAll(context.Context) ([]buckets.Credential, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []buckets.Credential
	for _, c := range f.creds {
		out = append(out, c)
	}
	return out, nil
}

func (f *fakeStore) Counts(context.Context, string) (buckets.Counts, error) {
	return buckets.Counts{Files: 3, Folders: 1}, nil
}

type fakeS3 struct {
	mu         sync.Mutex
	verifyFn   func(s3x.Conn) error
	hasObjects bool
	verified   []s3x.Conn
	cors       map[string][]string
}

func (f *fakeS3) Verify(_ context.Context, c s3x.Conn) (bool, error) {
	f.mu.Lock()
	f.verified = append(f.verified, c)
	fn, hasObjects := f.verifyFn, f.hasObjects
	f.mu.Unlock()
	if fn != nil {
		return hasObjects, fn(c)
	}
	return hasObjects, nil
}

func (f *fakeS3) Usage(context.Context, s3x.Conn) (s3x.Usage, error) {
	return s3x.Usage{Objects: 2, Bytes: 10}, nil
}

func (f *fakeS3) SetCORS(_ context.Context, c s3x.Conn, origins []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.cors == nil {
		f.cors = map[string][]string{}
	}
	f.cors[c.Bucket] = origins
	return nil
}

type recAudit struct {
	mu      sync.Mutex
	entries []audit.Entry
}

func (a *recAudit) Log(_ context.Context, e audit.Entry) {
	a.mu.Lock()
	a.entries = append(a.entries, e)
	a.mu.Unlock()
}

func (a *recAudit) actions() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []string
	for _, e := range a.entries {
		out = append(out, e.Action)
	}
	return out
}

// authStore is the minimum auth.Store needed to sign requests in with API keys.
type authStore struct {
	auth.Store
	users map[string]auth.User // api key hash -> user
}

func (a authStore) UserByAPIKeyHash(_ context.Context, h string) (auth.User, auth.APIKey, error) {
	u, ok := a.users[h]
	if !ok {
		return auth.User{}, auth.APIKey{}, auth.ErrNotFound
	}
	return u, auth.APIKey{ID: "k"}, nil
}

// ---- harness ----

type env struct {
	t      *testing.T
	store  *fakeStore
	s3     *fakeS3
	audit  *recAudit
	cipher *crypto.Cipher
	h      http.Handler
}

const (
	aliceKey = "flex_alice_key_000000000000000000000"
	bobKey   = "flex_bob_key_00000000000000000000000"
)

func newEnv(t *testing.T) *env {
	t.Helper()
	cipher, err := crypto.NewCipher(base64.StdEncoding.EncodeToString(make([]byte, 32)))
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	e := &env{t: t, store: newStore(), s3: &fakeS3{}, audit: &recAudit{}, cipher: cipher}
	svc := buckets.NewService(e.store, cipher, buckets.Options{S3: e.s3, Audit: e.audit, Logger: log, MaxBucketsPerUser: 3})
	as := authStore{users: map[string]auth.User{
		crypto.HashAPIKey(aliceKey): {ID: "alice", Email: "alice@example.com"},
		crypto.HashAPIKey(bobKey):   {ID: "bob", Email: "bob@example.com"},
	}}
	authH := auth.NewHandler(auth.NewService(as, auth.Options{Logger: log}), auth.HTTPOptions{Logger: log})
	e.h = server.New(server.Deps{Auth: authH, Buckets: buckets.NewHandler(svc, buckets.HTTPOptions{Logger: log}), Logger: log})
	return e
}

func (e *env) do(key, method, path, body string) *httptest.ResponseRecorder {
	e.t.Helper()
	r := httptest.NewRequest(method, "http://files.test"+path, strings.NewReader(body))
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	if key != "" {
		r.Header.Set("X-API-Key", key)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

func want(t *testing.T, w *httptest.ResponseRecorder, code int) {
	t.Helper()
	if w.Code != code {
		t.Fatalf("status %d, want %d: %s", w.Code, code, w.Body)
	}
}

type bucketResp struct {
	Bucket struct {
		buckets.View
		Counts buckets.Counts `json:"counts"`
	} `json:"bucket"`
}

func decodeBucket(t *testing.T, w *httptest.ResponseRecorder) bucketResp {
	t.Helper()
	var b bucketResp
	if err := json.Unmarshal(w.Body.Bytes(), &b); err != nil {
		t.Fatal(err)
	}
	return b
}

const newBucket = `{"bucket":"photos","endpoint":"https://abc.r2.cloudflarestorage.com/","region":"","provider":"cloudflare","accessKey":"AKIAEXAMPLE1234","secretKey":"secret/with+chars"}`

// ---- tests ----

func TestCreateReportsObjectsOnlyAtConnection(t *testing.T) {
	for _, has := range []bool{true, false} {
		e := newEnv(t)
		e.s3.hasObjects = has
		w := e.do(aliceKey, "POST", "/api/v2/buckets", newBucket)
		want(t, w, 201)
		b := decodeBucket(t, w).Bucket
		if b.HasObjects == nil || *b.HasObjects != has || len(e.s3.verified) != 1 {
			t.Fatalf("expected one verification and hasObjects=%v, got %s", has, w.Body)
		}
		list := e.do(aliceKey, "GET", "/api/v2/buckets", "")
		want(t, list, 200)
		if strings.Contains(list.Body.String(), "hasObjects") {
			t.Fatal("list should not return a stale connection-time hint")
		}
	}
}

func TestCreateStoresEncryptedAndHidesKeys(t *testing.T) {
	e := newEnv(t)
	w := e.do(aliceKey, "POST", "/api/v2/buckets", newBucket)
	want(t, w, 201)
	if strings.Contains(w.Body.String(), "secret/with+chars") || strings.Contains(w.Body.String(), "AKIAEXAMPLE1234") {
		t.Fatalf("response leaks keys: %s", w.Body)
	}
	b := decodeBucket(t, w).Bucket
	if b.Endpoint != "abc.r2.cloudflarestorage.com" || b.Region != "auto" || b.Provider != "CLOUDFLARE" || b.AccessKeyHint != "AKIA…1234" {
		t.Fatalf("view = %+v", b.View)
	}
	c := e.store.creds[b.ID]
	if !crypto.IsEncrypted(c.AccessKeyEnc) || !crypto.IsEncrypted(c.SecretKeyEnc) {
		t.Fatal("keys must be stored encrypted")
	}
	if sk, _ := e.cipher.Decrypt(c.SecretKeyEnc); sk != "secret/with+chars" {
		t.Fatalf("secret round trip = %q", sk)
	}
	if c.Hash != crypto.CredentialHash("photos", "AKIAEXAMPLE1234", "secret/with+chars") {
		t.Fatal("credentialHash must match v1's formula")
	}
	if got := e.audit.actions(); !slices.Equal(got, []string{"BUCKET_ADD"}) {
		t.Fatalf("audit = %v", got)
	}
}

func TestCreateRejectsDuplicateAndEnforcesLimit(t *testing.T) {
	e := newEnv(t)
	want(t, e.do(aliceKey, "POST", "/api/v2/buckets", newBucket), 201)
	w := e.do(bobKey, "POST", "/api/v2/buckets", newBucket)
	want(t, w, 409)

	for i := 0; i < 2; i++ {
		body := strings.Replace(newBucket, `"photos"`, `"b`+string(rune('a'+i))+`x"`, 1)
		want(t, e.do(aliceKey, "POST", "/api/v2/buckets", body), 201)
	}
	w = e.do(aliceKey, "POST", "/api/v2/buckets", strings.Replace(newBucket, `"photos"`, `"fourth"`, 1))
	want(t, w, 403)
	if !strings.Contains(w.Body.String(), "bucket_limit") {
		t.Fatalf("body = %s", w.Body)
	}
}

func TestVerifyFailureIsNotSaved(t *testing.T) {
	e := newEnv(t)
	e.s3.verifyFn = func(s3x.Conn) error {
		return &s3x.Error{Code: "bad_secret_key", Message: "The secret key does not match the access key."}
	}
	w := e.do(aliceKey, "POST", "/api/v2/buckets", newBucket)
	want(t, w, 422)
	if !strings.Contains(w.Body.String(), `"code":"bad_secret_key"`) {
		t.Fatalf("body = %s", w.Body)
	}
	if len(e.store.creds) != 0 {
		t.Fatal("failed verification must not save")
	}
	want(t, e.do(aliceKey, "POST", "/api/v2/buckets/verify", newBucket), 422)
	e.s3.verifyFn = nil
	want(t, e.do(aliceKey, "POST", "/api/v2/buckets/verify", newBucket), 200)
	if len(e.store.creds) != 0 {
		t.Fatal("verify must not save")
	}
}

func TestValidation(t *testing.T) {
	e := newEnv(t)
	for _, body := range []string{
		strings.Replace(newBucket, `"photos"`, `""`, 1),
		strings.Replace(newBucket, `https://abc.r2.cloudflarestorage.com/`, `https://x.com/path`, 1),
		strings.Replace(newBucket, `"cloudflare"`, `"dropbox"`, 1),
		strings.Replace(newBucket, `"AKIAEXAMPLE1234"`, `"has space"`, 1),
		strings.Replace(newBucket, `"region":""`, `"region":"us east"`, 1),
	} {
		want(t, e.do(aliceKey, "POST", "/api/v2/buckets", body), 400)
	}
	if len(e.s3.verified) != 0 {
		t.Fatal("invalid input must not reach the provider")
	}
}

func TestOwnershipAndTeamAccess(t *testing.T) {
	e := newEnv(t)
	id := decodeBucket(t, e.do(aliceKey, "POST", "/api/v2/buckets", newBucket)).Bucket.ID

	// Bob can't see, change, or delete Alice's bucket: 404 hides that it exists.
	want(t, e.do(bobKey, "GET", "/api/v2/buckets/"+id, ""), 404)
	want(t, e.do(bobKey, "DELETE", "/api/v2/buckets/"+id, ""), 404)
	want(t, e.do(bobKey, "PATCH", "/api/v2/buckets/"+id, `{"region":"auto"}`), 404)
	want(t, e.do(bobKey, "GET", "/api/v1/buckets/"+id, ""), 404)

	// Share with a team Bob is in, read-only.
	e.store.teams[id] = &buckets.TeamShare{TeamID: "t1", TeamName: "Studio", DisplayName: "Studio photos", Permission: buckets.ReadOnly}
	e.store.members["t1"] = []string{"alice", "bob"}

	w := e.do(bobKey, "GET", "/api/v2/buckets/"+id, "")
	want(t, w, 200)
	b := decodeBucket(t, w).Bucket
	if b.Access.Role != "team" || b.Access.Permission != buckets.ReadOnly || b.Name != "Studio photos" || b.AccessKeyHint != "" {
		t.Fatalf("team view = %+v", b.View)
	}
	want(t, e.do(bobKey, "DELETE", "/api/v2/buckets/"+id, ""), 403)
	want(t, e.do(bobKey, "PATCH", "/api/v2/buckets/"+id, `{"region":"auto"}`), 403)
	want(t, e.do(bobKey, "POST", "/api/v2/buckets/"+id+"/cors", `{"origins":["https://x.test"]}`), 403)
	want(t, e.do(bobKey, "GET", "/api/v2/buckets/"+id+"/usage", ""), 200)
	// v1's API only listed owned buckets.
	w = e.do(bobKey, "GET", "/api/v1/buckets", "")
	want(t, w, 200)
	if strings.TrimSpace(w.Body.String()) != "[]" {
		t.Fatalf("v1 list for team member = %s", w.Body)
	}
	var list struct{ Buckets []buckets.View }
	w = e.do(bobKey, "GET", "/api/v2/buckets", "")
	want(t, w, 200)
	_ = json.Unmarshal(w.Body.Bytes(), &list)
	if len(list.Buckets) != 1 || list.Buckets[0].Team.Name != "Studio" {
		t.Fatalf("v2 list = %s", w.Body)
	}

	// Remove Bob from the team: access is gone.
	e.store.members["t1"] = []string{"alice"}
	want(t, e.do(bobKey, "GET", "/api/v2/buckets/"+id, ""), 404)
}

func TestConnPermissionRanks(t *testing.T) {
	e := newEnv(t)
	cipher := e.cipher
	svc := buckets.NewService(e.store, cipher, buckets.Options{S3: e.s3})
	id := decodeBucket(t, e.do(aliceKey, "POST", "/api/v2/buckets", newBucket)).Bucket.ID
	e.store.teams[id] = &buckets.TeamShare{TeamID: "t1", Permission: buckets.ReadWrite}
	e.store.members["t1"] = []string{"bob"}
	ctx := context.Background()
	c, _, err := svc.Conn(ctx, "bob", id, buckets.ReadWrite)
	if err != nil || c.SecretKey != "secret/with+chars" {
		t.Fatalf("read-write conn: %v", err)
	}
	if _, _, err := svc.Conn(ctx, "bob", id, buckets.FullAccess); !errors.Is(err, buckets.ErrForbidden) {
		t.Fatalf("full access for READ_WRITE member: %v", err)
	}
	if _, _, err := svc.Conn(ctx, "alice", id, buckets.FullAccess); err != nil {
		t.Fatalf("owner: %v", err)
	}
	if _, _, err := svc.Conn(ctx, "mallory", id, buckets.ReadOnly); !errors.Is(err, buckets.ErrNotFound) {
		t.Fatalf("stranger: %v", err)
	}
}

func TestUpdateReverifiesAndKeepsBucketName(t *testing.T) {
	e := newEnv(t)
	id := decodeBucket(t, e.do(aliceKey, "POST", "/api/v2/buckets", newBucket)).Bucket.ID
	before := e.store.creds[id]

	e.s3.verifyFn = func(c s3x.Conn) error {
		if c.SecretKey == "wrong" {
			return &s3x.Error{Code: "bad_secret_key", Message: "no"}
		}
		return nil
	}
	want(t, e.do(aliceKey, "PATCH", "/api/v2/buckets/"+id, `{"secretKey":"wrong"}`), 422)
	if e.store.creds[id].SecretKeyEnc != before.SecretKeyEnc {
		t.Fatal("failed update must not change the stored key")
	}
	want(t, e.do(aliceKey, "PATCH", "/api/v2/buckets/"+id, `{"bucket":"other"}`), 400) // unknown field

	w := e.do(aliceKey, "PATCH", "/api/v2/buckets/"+id, `{"secretKey":"rotated-secret","endpoint":"http://minio.lan:9000"}`)
	want(t, w, 200)
	b := decodeBucket(t, w).Bucket
	if b.Bucket != "photos" || b.Endpoint != "http://minio.lan:9000" {
		t.Fatalf("after update = %+v", b.View)
	}
	after := e.store.creds[id]
	if after.Hash != crypto.CredentialHash("photos", "AKIAEXAMPLE1234", "rotated-secret") {
		t.Fatal("hash not recomputed")
	}
	last := e.s3.verified[len(e.s3.verified)-1]
	if last.SecretKey != "rotated-secret" || last.AccessKey != "AKIAEXAMPLE1234" {
		t.Fatalf("verify used %+v", last)
	}
	if got := e.audit.actions(); got[len(got)-1] != "BUCKET_UPDATE" {
		t.Fatalf("audit = %v", got)
	}
}

func TestDeleteDisconnectsOnly(t *testing.T) {
	e := newEnv(t)
	id := decodeBucket(t, e.do(aliceKey, "POST", "/api/v2/buckets", newBucket)).Bucket.ID
	want(t, e.do(aliceKey, "DELETE", "/api/v2/buckets/"+id, ""), 204)
	if len(e.store.deleted) != 1 {
		t.Fatal("store delete not called")
	}
	want(t, e.do(aliceKey, "GET", "/api/v2/buckets/"+id, ""), 404)
	if got := e.audit.actions(); got[len(got)-1] != "BUCKET_DELETE" {
		t.Fatalf("audit = %v", got)
	}
}

func TestCORS(t *testing.T) {
	e := newEnv(t)
	id := decodeBucket(t, e.do(aliceKey, "POST", "/api/v2/buckets", newBucket)).Bucket.ID
	w := e.do(aliceKey, "POST", "/api/v2/buckets/"+id+"/cors", `{"origins":["https://Files.Example.com/","https://files.example.com"]}`)
	want(t, w, 200)
	if got := e.s3.cors["photos"]; !slices.Equal(got, []string{"https://files.example.com"}) {
		t.Fatalf("origins sent = %v", got)
	}
	want(t, e.do(aliceKey, "POST", "/api/v2/buckets/"+id+"/cors", `{"origins":["javascript:alert(1)"]}`), 400)
	want(t, e.do(aliceKey, "POST", "/api/v2/buckets/"+id+"/cors", `{"origins":["*"]}`), 400)

	// Providers without PutBucketCors get a clear "not applied".
	c := e.store.creds[id]
	c.Provider = "BACKBLAZE"
	e.store.creds[id] = c
	w = e.do(aliceKey, "POST", "/api/v2/buckets/"+id+"/cors", `{"origins":["https://files.example.com"]}`)
	want(t, w, 200)
	if !strings.Contains(w.Body.String(), `"applied":false`) {
		t.Fatalf("body = %s", w.Body)
	}
}

func TestV1Shapes(t *testing.T) {
	e := newEnv(t)
	id := decodeBucket(t, e.do(aliceKey, "POST", "/api/v2/buckets", newBucket)).Bucket.ID
	w := e.do(aliceKey, "GET", "/api/v1/buckets", "")
	want(t, w, 200)
	var list []map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil || len(list) != 1 {
		t.Fatalf("v1 list = %s", w.Body)
	}
	for _, k := range []string{"id", "bucket", "region", "provider", "endpointUrl", "createdAt", "updatedAt", "userId"} {
		if _, ok := list[0][k]; !ok {
			t.Errorf("v1 list item missing %q", k)
		}
	}
	w = e.do(aliceKey, "GET", "/api/v1/buckets/"+id, "")
	want(t, w, 200)
	var one map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &one)
	if one["name"] != "photos" || one["fileCount"] != float64(3) || one["folderCount"] != float64(1) {
		t.Fatalf("v1 get = %s", w.Body)
	}
}

func TestRequiresSignIn(t *testing.T) {
	e := newEnv(t)
	want(t, e.do("", "GET", "/api/v2/buckets", ""), 401)
	want(t, e.do("", "GET", "/api/v1/buckets", ""), 401)
	want(t, e.do("flex_nope", "GET", "/api/v2/buckets", ""), 401)
}
