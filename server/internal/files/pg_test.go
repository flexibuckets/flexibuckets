package files_test

// Service tests against real Postgres with an in-memory S3. They run only
// when FB_TEST_DATABASE_URL is set, and they wipe the public schema:
//
//	FB_TEST_DATABASE_URL=postgres://postgres:test@localhost:55432/postgres?sslmode=disable

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/flexibuckets/flexibuckets/server/internal/audit"
	"github.com/flexibuckets/flexibuckets/server/internal/auth"
	"github.com/flexibuckets/flexibuckets/server/internal/buckets"
	"github.com/flexibuckets/flexibuckets/server/internal/crypto"
	"github.com/flexibuckets/flexibuckets/server/internal/db"
	"github.com/flexibuckets/flexibuckets/server/internal/files"
	"github.com/flexibuckets/flexibuckets/server/internal/s3x"
	"github.com/flexibuckets/flexibuckets/server/internal/server"
)

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

// ---- fake S3 ----

type fakeS3 struct {
	mu         sync.Mutex
	data       map[string][]byte
	sizes      map[string]int64
	uploads    map[string]map[int]int64 // uploadId -> part -> size
	n          int
	failRemove string // keys containing this fail to delete
	modified   map[string]time.Time
}

func newFakeS3() *fakeS3 {
	return &fakeS3{data: map[string][]byte{}, sizes: map[string]int64{}, uploads: map[string]map[int]int64{}}
}

func (f *fakeS3) put(key, content string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.data[key], f.sizes[key] = []byte(content), int64(len(content))
}

// putAt stores an object last changed at t, as an object put by another tool would be.
func (f *fakeS3) putAt(key, content string, t time.Time) {
	f.put(key, content)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.modified == nil {
		f.modified = map[string]time.Time{}
	}
	f.modified[key] = t
}

func (f *fakeS3) putPart(uploadID string, n int, size int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.uploads[uploadID][n] = size
}

func (f *fakeS3) has(key string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.sizes[key]
	return ok
}

func (f *fakeS3) PresignPut(_ context.Context, _ s3x.Conn, key string, _ time.Duration) (string, error) {
	return "fake://put/" + key, nil
}
func (f *fakeS3) PresignGet(_ context.Context, _ s3x.Conn, key string, _ time.Duration, name string, inline bool) (string, error) {
	return fmt.Sprintf("fake://get/%s?name=%s&inline=%v", key, name, inline), nil
}
func (f *fakeS3) CreateMultipart(_ context.Context, _ s3x.Conn, key, _ string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.n++
	id := fmt.Sprintf("up%d", f.n)
	f.uploads[id] = map[int]int64{}
	return id, nil
}
func (f *fakeS3) PresignPart(_ context.Context, _ s3x.Conn, key, id string, n int, _ time.Duration) (string, error) {
	return fmt.Sprintf("fake://part/%s/%d", id, n), nil
}
func (f *fakeS3) ListParts(_ context.Context, _ s3x.Conn, _, id string) ([]s3x.Part, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	parts, ok := f.uploads[id]
	if !ok {
		return nil, &s3x.Error{Code: "no_such_upload", Message: "gone"}
	}
	var out []s3x.Part
	for n, sz := range parts {
		out = append(out, s3x.Part{Number: n, ETag: fmt.Sprint(n), Size: sz})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Number < out[j].Number })
	return out, nil
}
func (f *fakeS3) CompleteMultipart(_ context.Context, _ s3x.Conn, key, id string, parts []s3x.Part) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	var total int64
	for _, p := range parts {
		total += f.uploads[id][p.Number]
	}
	delete(f.uploads, id)
	f.sizes[key] = total
	return nil
}
func (f *fakeS3) AbortMultipart(_ context.Context, _ s3x.Conn, _, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.uploads, id)
	return nil
}
func (f *fakeS3) Stat(_ context.Context, _ s3x.Conn, key string) (s3x.ObjectInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	sz, ok := f.sizes[key]
	if !ok {
		return s3x.ObjectInfo{}, s3x.ErrNoSuchKey
	}
	return s3x.ObjectInfo{Key: key, Size: sz}, nil
}
func (f *fakeS3) Get(_ context.Context, _ s3x.Conn, key string) (io.ReadCloser, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	d, ok := f.data[key]
	if !ok {
		return nil, s3x.ErrNoSuchKey
	}
	return io.NopCloser(bytes.NewReader(d)), nil
}
func (f *fakeS3) Remove(_ context.Context, _ s3x.Conn, keys []string) map[string]error {
	f.mu.Lock()
	defer f.mu.Unlock()
	failed := map[string]error{}
	for _, k := range keys {
		if f.failRemove != "" && strings.Contains(k, f.failRemove) {
			failed[k] = &s3x.Error{Code: "access_denied", Message: "denied"}
			continue
		}
		delete(f.data, k)
		delete(f.sizes, k)
	}
	return failed
}
func (f *fakeS3) Walk(_ context.Context, _ s3x.Conn, fn func(s3x.ObjectInfo) bool) error {
	f.mu.Lock()
	keys := make([]string, 0, len(f.sizes))
	for k := range f.sizes {
		keys = append(keys, k)
	}
	sizes, modified := f.sizes, f.modified
	f.mu.Unlock()
	sort.Strings(keys)
	for _, k := range keys {
		if !fn(s3x.ObjectInfo{Key: k, Size: sizes[k], LastModified: modified[k]}) {
			return nil
		}
	}
	return nil
}

// okBuckets accepts any connection, so buckets can be created without S3.
type okBuckets struct{}

func (okBuckets) Verify(context.Context, s3x.Conn) (bool, error)     { return false, nil }
func (okBuckets) Usage(context.Context, s3x.Conn) (s3x.Usage, error) { return s3x.Usage{}, nil }
func (okBuckets) SetCORS(context.Context, s3x.Conn, []string) error  { return nil }

// ---- harness ----

type pgEnv struct {
	t      *testing.T
	ctx    context.Context
	pool   *pgxpool.Pool
	s3     *fakeS3
	svc    *files.Service
	bkt    *buckets.Service
	bucket string // alice's bucket, shared read-write with bob's team
	clock  *time.Time
}

var (
	alice = files.Actor{UserID: "alice", IP: "192.0.2.1"}
	bob   = files.Actor{UserID: "bob"}
	carol = files.Actor{UserID: "carol"}
)

func newPG(t *testing.T, o files.Options) *pgEnv {
	t.Helper()
	dbURL := os.Getenv("FB_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("FB_TEST_DATABASE_URL not set; skipping Postgres test")
	}
	ctx := context.Background()
	pool, err := db.Open(ctx, dbURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := pool.Exec(ctx, `DROP SCHEMA public CASCADE; CREATE SCHEMA public`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx, pool, quiet); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO "User" ("id", "email", "name", "updatedAt") VALUES
		('alice', 'alice@example.com', 'Alice', now()), ('bob', 'bob@example.com', 'Bob', now()),
		('carol', 'carol@example.com', 'Carol', now())`); err != nil {
		t.Fatal(err)
	}
	cipher, _ := crypto.NewCipher(base64.StdEncoding.EncodeToString(make([]byte, 32)))
	bkt := buckets.NewService(buckets.NewPGStore(pool), cipher, buckets.Options{S3: okBuckets{}, Logger: quiet})
	v, _, err := bkt.Create(ctx, buckets.Actor{UserID: "alice"}, buckets.Input{Bucket: "photos", Endpoint: "http://localhost:9",
		Region: "us-east-1", AccessKey: "AKIAEXAMPLE1234", SecretKey: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO "Team" ("id", "name", "ownerId", "updatedAt") VALUES ('t1', 'Studio', 'alice', now());
		INSERT INTO "TeamMember" ("id", "userId", "teamId", "role") VALUES ('m1', 'alice', 't1', 'OWNER'), ('m2', 'bob', 't1', 'MEMBER');
		INSERT INTO "TeamSharedBucket" ("id", "teamId", "s3CredentialId", "name", "addedById", "permissions")
			VALUES ('s1', 't1', '`+v.ID+`', 'Studio', 'alice', 'READ_WRITE');`); err != nil {
		t.Fatal(err)
	}
	e := &pgEnv{t: t, ctx: ctx, pool: pool, s3: newFakeS3(), bkt: bkt, bucket: v.ID}
	now := time.Now()
	e.clock = &now
	o.S3, o.Logger, o.Audit = e.s3, quiet, audit.NewPG(pool, quiet)
	o.Now = func() time.Time { return *e.clock }
	e.svc = files.NewService(files.NewPGStore(pool), bkt, o)
	return e
}

// upload runs start → PUT → complete like a client would.
func (e *pgEnv) upload(act files.Actor, folder *string, name, content string, c files.Conflict) (files.File, error) {
	e.t.Helper()
	u, err := e.svc.StartUpload(e.ctx, act, e.bucket, files.UploadInput{FolderID: folder, Name: name, Size: int64(len(content)), OnConflict: c})
	if err != nil {
		return files.File{}, err
	}
	if u.Mode != "single" || u.URL != "fake://put/"+u.Key {
		e.t.Fatalf("upload = %+v", u)
	}
	e.s3.put(u.Key, content)
	return e.svc.CompleteUpload(e.ctx, act, u.ID)
}

func (e *pgEnv) mustUpload(act files.Actor, folder *string, name, content string) files.File {
	e.t.Helper()
	f, err := e.upload(act, folder, name, content, "")
	if err != nil {
		e.t.Fatalf("upload %s: %v", name, err)
	}
	return f
}

func (e *pgEnv) userTotal(id string) string {
	var s string
	if err := e.pool.QueryRow(e.ctx, `SELECT "totalUploadSize" FROM "User" WHERE "id" = $1`, id).Scan(&s); err != nil {
		e.t.Fatal(err)
	}
	return s
}

func (e *pgEnv) folderSize(id string) int64 {
	e.t.Helper()
	f, err := e.svc.GetFolder(e.ctx, "alice", id)
	if err != nil {
		e.t.Fatal(err)
	}
	return f.Size
}

func (e *pgEnv) auditActions() []string {
	rows, err := e.pool.Query(e.ctx, `SELECT "action"::text FROM "AuditLog" ORDER BY "createdAt", "id"`)
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var a string
		_ = rows.Scan(&a)
		out = append(out, a)
	}
	return out
}

func ptr(s string) *string { return &s }

// ---- tests ----

func TestUploadsConflictsAndSizes(t *testing.T) {
	e := newPG(t, files.Options{})
	photos, created, err := e.svc.EnsureFolder(e.ctx, alice, e.bucket, nil, "Photos/2026")
	if err != nil || created != 2 || photos.Name != "2026" {
		t.Fatalf("ensure = %+v, %d, %v", photos, created, err)
	}
	if again, created, _ := e.svc.EnsureFolder(e.ctx, alice, e.bucket, nil, "/Photos//2026/"); again.ID != photos.ID || created != 0 {
		t.Fatalf("ensure again = %+v, %d", again, created)
	}

	f := e.mustUpload(alice, &photos.ID, "beach.jpg", "12345")
	if f.Key != "Photos/2026/beach.jpg" || f.Type != "image/jpeg" || f.Size != 5 || f.UploadedBy != "Alice" {
		t.Fatalf("file = %+v", f)
	}
	parent := *photos.ParentID
	if e.folderSize(photos.ID) != 5 || e.folderSize(parent) != 5 || e.userTotal("alice") != "5" {
		t.Fatalf("sizes: %d %d %s", e.folderSize(photos.ID), e.folderSize(parent), e.userTotal("alice"))
	}

	// Same name: rename by default, refuse with "fail", overwrite with "replace".
	f2 := e.mustUpload(alice, &photos.ID, "beach.jpg", "123")
	if f2.Name != "beach (1).jpg" || f2.Key != "Photos/2026/beach (1).jpg" {
		t.Fatalf("renamed = %+v", f2)
	}
	var nt *files.NameTakenError
	if _, err := e.upload(alice, &photos.ID, "beach.jpg", "x", files.ConflictFail); !errors.As(err, &nt) || nt.ExistingID != f.ID {
		t.Fatalf("fail mode: %v", err)
	}
	r, err := e.upload(alice, &photos.ID, "beach.jpg", "1234567890", files.ConflictReplace)
	if err != nil || r.ID != f.ID || r.Key != f.Key || r.Size != 10 {
		t.Fatalf("replace = %+v, %v", r, err)
	}
	if e.folderSize(photos.ID) != 13 || e.folderSize(parent) != 13 || e.userTotal("alice") != "13" {
		t.Fatalf("sizes after replace: %d %d %s", e.folderSize(photos.ID), e.folderSize(parent), e.userTotal("alice"))
	}

	// An upload in progress holds its name.
	pending, err := e.svc.StartUpload(e.ctx, alice, e.bucket, files.UploadInput{Name: "notes.txt", Size: 1})
	if err != nil {
		t.Fatal(err)
	}
	other, err := e.svc.StartUpload(e.ctx, alice, e.bucket, files.UploadInput{Name: "notes.txt", Size: 1})
	if err != nil || other.Name != "notes (1).txt" {
		t.Fatalf("second pending = %+v, %v", other, err)
	}
	if _, err := e.svc.StartUpload(e.ctx, alice, e.bucket, files.UploadInput{Name: "notes.txt", Size: 1, OnConflict: files.ConflictReplace}); !errors.Is(err, files.ErrBusy) {
		t.Fatalf("replace while pending: %v", err)
	}
	// Completing before the bytes arrive is refused.
	var ie *files.IncompleteError
	if _, err := e.svc.CompleteUpload(e.ctx, alice, pending.ID); !errors.As(err, &ie) {
		t.Fatalf("complete without object: %v", err)
	}
	// Only the uploader can see or finish their session.
	if _, err := e.svc.CompleteUpload(e.ctx, bob, pending.ID); !errors.Is(err, files.ErrNotFound) {
		t.Fatalf("bob completing alice's upload: %v", err)
	}

	// A renamed file keeps its key, so a new upload of the old name gets
	// the name but a different key.
	n := "sunset.jpg"
	if _, err := e.svc.UpdateFile(e.ctx, alice, f2.ID, files.FilePatch{Name: &n}); err != nil {
		t.Fatal(err)
	}
	f3 := e.mustUpload(alice, &photos.ID, "beach (1).jpg", "z")
	if f3.Name != "beach (1).jpg" || f3.Key == f2.Key || !strings.HasPrefix(f3.Key, "Photos/2026/beach (1)-") {
		t.Fatalf("reused name = %+v (old key %q)", f3, f2.Key)
	}

	// Validation.
	var ve *files.ValidationError
	for _, in := range []files.UploadInput{{Name: "a/b"}, {Name: "x", Size: -1}, {Name: "x", OnConflict: "merge"}, {Name: "x", Type: "nope"}} {
		if _, err := e.svc.StartUpload(e.ctx, alice, e.bucket, in); !errors.As(err, &ve) {
			t.Errorf("%+v: %v", in, err)
		}
	}
	deep := strings.Repeat("d", 250)
	path := strings.Repeat(deep+"/", 4)
	far, _, err := e.svc.EnsureFolder(e.ctx, alice, e.bucket, nil, path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.StartUpload(e.ctx, alice, e.bucket, files.UploadInput{FolderID: &far.ID, Name: strings.Repeat("n", 100), Size: 1}); !errors.As(err, &ve) {
		t.Fatalf("key over 1024 bytes: %v", err)
	}

	// Folder of another bucket, or a stranger, is not found.
	if _, err := e.svc.StartUpload(e.ctx, carol, e.bucket, files.UploadInput{Name: "x", Size: 1}); !errors.Is(err, files.ErrNotFound) {
		t.Fatalf("stranger upload: %v", err)
	}
}

func TestMultipartResumeAbortAndSweep(t *testing.T) {
	const mib = 1 << 20
	e := newPG(t, files.Options{MultipartThreshold: 8 * mib, MinPartSize: 5 * mib})
	u, err := e.svc.StartUpload(e.ctx, alice, e.bucket, files.UploadInput{Name: "video.mp4", Size: 12 * mib})
	if err != nil {
		t.Fatal(err)
	}
	if u.Mode != "multipart" || u.PartSize != 5*mib || u.PartCount != 3 || len(u.Parts) != 3 || u.URL != "" {
		t.Fatalf("upload = %+v", u)
	}
	if !u.ExpiresAt.After(time.Now().Add(6 * 24 * time.Hour)) {
		t.Fatalf("multipart uploads should stay resumable for days, expires %v", u.ExpiresAt)
	}
	uploadID := strings.Split(u.Parts[0].URL, "/")[3]
	e.s3.putPart(uploadID, 1, 5*mib)
	e.s3.putPart(uploadID, 2, 5*mib)

	st, err := e.svc.UploadStatus(e.ctx, alice, u.ID)
	if err != nil || len(st.Uploaded) != 2 {
		t.Fatalf("status = %+v, %v", st, err)
	}
	var ie *files.IncompleteError
	if _, err := e.svc.CompleteUpload(e.ctx, alice, u.ID); !errors.As(err, &ie) || len(ie.Missing) != 1 || ie.Missing[0] != 3 {
		t.Fatalf("complete with part 3 missing: %v", err)
	}
	signed, err := e.svc.SignParts(e.ctx, alice, u.ID, []int{3})
	if err != nil || len(signed.Parts) != 1 || signed.Parts[0].Number != 3 {
		t.Fatalf("sign = %+v, %v", signed, err)
	}
	if _, err := e.svc.SignParts(e.ctx, alice, u.ID, []int{4}); err == nil {
		t.Fatal("part out of range accepted")
	}
	e.s3.putPart(uploadID, 3, 2*mib)
	f, err := e.svc.CompleteUpload(e.ctx, alice, u.ID)
	if err != nil || f.Size != 12*mib || f.ID != u.FileID {
		t.Fatalf("complete = %+v, %v", f, err)
	}
	if _, err := e.svc.UploadStatus(e.ctx, alice, u.ID); !errors.Is(err, files.ErrNotFound) {
		t.Fatalf("session should be gone: %v", err)
	}

	// Abort discards the parts.
	a, _ := e.svc.StartUpload(e.ctx, alice, e.bucket, files.UploadInput{Name: "big.bin", Size: 20 * mib})
	if err := e.svc.AbortUpload(e.ctx, alice, a.ID); err != nil {
		t.Fatal(err)
	}
	if len(e.s3.uploads) != 0 {
		t.Fatalf("abort left uploads: %v", e.s3.uploads)
	}

	// Expired sessions are swept, and their names freed.
	s, _ := e.svc.StartUpload(e.ctx, alice, e.bucket, files.UploadInput{Name: "stale.bin", Size: 20 * mib})
	single, _ := e.svc.StartUpload(e.ctx, alice, e.bucket, files.UploadInput{Name: "stale.txt", Size: 1})
	if _, err := e.pool.Exec(e.ctx, `UPDATE fb_upload_sessions SET expires_at = now() - interval '1 minute'`); err != nil {
		t.Fatal(err)
	}
	if n, err := e.svc.Sweep(e.ctx); err != nil || n != 2 {
		t.Fatalf("sweep = %d, %v", n, err)
	}
	if len(e.s3.uploads) != 0 {
		t.Fatalf("sweep left multipart uploads: %v", e.s3.uploads)
	}
	for _, id := range []string{s.ID, single.ID} {
		if _, err := e.svc.UploadStatus(e.ctx, alice, id); !errors.Is(err, files.ErrNotFound) {
			t.Fatalf("swept session %s: %v", id, err)
		}
	}
	if again, _ := e.svc.StartUpload(e.ctx, alice, e.bucket, files.UploadInput{Name: "stale.txt", Size: 1}); again.Name != "stale.txt" {
		t.Fatalf("name not freed: %+v", again)
	}
}

func TestRenameMoveListAndAccess(t *testing.T) {
	e := newPG(t, files.Options{})
	docs, _ := e.svc.CreateFolder(e.ctx, alice, e.bucket, nil, "Docs")
	archive, _ := e.svc.CreateFolder(e.ctx, alice, e.bucket, nil, "Archive")
	sub, _ := e.svc.CreateFolder(e.ctx, alice, e.bucket, &docs.ID, "Sub")
	var nt *files.NameTakenError
	if _, err := e.svc.CreateFolder(e.ctx, alice, e.bucket, nil, "Docs"); !errors.As(err, &nt) || nt.ExistingID != docs.ID {
		t.Fatalf("duplicate folder: %v", err)
	}
	f := e.mustUpload(alice, &sub.ID, "a.txt", "aaaa")
	if e.folderSize(docs.ID) != 4 {
		t.Fatalf("docs size = %d", e.folderSize(docs.ID))
	}

	// Move the file to Archive: sizes follow, key does not change.
	moved, err := e.svc.UpdateFile(e.ctx, alice, f.ID, files.FilePatch{FolderID: files.OptionalID{Set: true, Value: &archive.ID}})
	if err != nil || moved.Key != f.Key || *moved.FolderID != archive.ID {
		t.Fatalf("move = %+v, %v", moved, err)
	}
	if e.folderSize(docs.ID) != 0 || e.folderSize(sub.ID) != 0 || e.folderSize(archive.ID) != 4 {
		t.Fatalf("sizes after move: docs %d sub %d archive %d", e.folderSize(docs.ID), e.folderSize(sub.ID), e.folderSize(archive.ID))
	}
	// To the root with null.
	if m, err := e.svc.UpdateFile(e.ctx, alice, f.ID, files.FilePatch{FolderID: files.OptionalID{Set: true}}); err != nil || m.FolderID != nil {
		t.Fatalf("move to root = %+v, %v", m, err)
	}

	// Folder moves: not into itself; sizes follow; name clashes refused.
	if _, err := e.svc.UpdateFolder(e.ctx, alice, docs.ID, files.FolderPatch{ParentID: files.OptionalID{Set: true, Value: &sub.ID}}); !errors.Is(err, files.ErrIntoItself) {
		t.Fatalf("move into child: %v", err)
	}
	e.mustUpload(alice, &sub.ID, "b.txt", "bb")
	if _, err := e.svc.UpdateFolder(e.ctx, alice, sub.ID, files.FolderPatch{ParentID: files.OptionalID{Set: true, Value: &archive.ID}}); err != nil {
		t.Fatal(err)
	}
	if e.folderSize(docs.ID) != 0 || e.folderSize(archive.ID) != 2 {
		t.Fatalf("sizes after folder move: docs %d archive %d", e.folderSize(docs.ID), e.folderSize(archive.ID))
	}
	name := "Archive"
	if _, err := e.svc.UpdateFolder(e.ctx, alice, docs.ID, files.FolderPatch{Name: &name}); !errors.As(err, &nt) {
		t.Fatalf("rename onto sibling: %v", err)
	}
	d, err := e.svc.GetFolder(e.ctx, "alice", sub.ID)
	if err != nil || len(d.Path) != 2 || d.Path[0].Name != "Archive" || d.Path[1].Name != "Sub" {
		t.Fatalf("path = %+v, %v", d.Path, err)
	}

	// Listing, paged.
	for i := 0; i < 5; i++ {
		e.mustUpload(alice, &docs.ID, fmt.Sprintf("f%d.txt", i), "x")
	}
	l, err := e.svc.List(e.ctx, "alice", e.bucket, &docs.ID, "", 2)
	if err != nil || len(l.Files) != 2 || l.Next == "" || l.Files[0].Name != "f0.txt" || l.Folder.ID != docs.ID {
		t.Fatalf("page 1 = %+v, %v", l, err)
	}
	var names []string
	for cursor := ""; ; {
		l, err := e.svc.List(e.ctx, "alice", e.bucket, &docs.ID, cursor, 2)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range l.Files {
			names = append(names, f.Name)
		}
		if cursor = l.Next; cursor == "" {
			break
		}
	}
	if strings.Join(names, ",") != "f0.txt,f1.txt,f2.txt,f3.txt,f4.txt" {
		t.Fatalf("paged names = %v", names)
	}
	root, _ := e.svc.List(e.ctx, "alice", e.bucket, nil, "", 0)
	if len(root.Folders) != 2 || len(root.Files) != 1 || root.Folders[0].Name != "Archive" || root.Folders[0].Items != 1 || root.Folders[1].Items != 5 || root.Bucket.Access.Role != "owner" {
		t.Fatalf("root = %+v", root)
	}
	if res, err := e.svc.Search(e.ctx, "bob", e.bucket, "F3"); err != nil || len(res.Files) != 1 || res.Files[0].Name != "f3.txt" {
		t.Fatalf("search = %+v, %v", res, err)
	}
	if res, _ := e.svc.Search(e.ctx, "alice", e.bucket, "%"); len(res.Files) != 0 {
		t.Fatalf("%% should be literal, got %+v", res.Files)
	}

	// Team access: bob (read-write) uploads and edits, but deletes only his own.
	bf := e.mustUpload(bob, &docs.ID, "bob.txt", "b")
	if bf.UploadedBy != "Bob" {
		t.Fatalf("uploadedBy = %q", bf.UploadedBy)
	}
	if _, err := e.svc.DeleteFile(e.ctx, bob, f.ID, false); !errors.Is(err, files.ErrForbidden) {
		t.Fatalf("bob deleting alice's file: %v", err)
	}
	if _, err := e.svc.DeleteFolder(e.ctx, bob, docs.ID, false); !errors.Is(err, files.ErrForbidden) {
		t.Fatalf("bob deleting a folder: %v", err)
	}
	if res, err := e.svc.DeleteFile(e.ctx, bob, bf.ID, false); err != nil || !res.Trashed || !e.s3.has(bf.Key) {
		t.Fatalf("bob deleting own file: %v", err)
	}
	// Replacing someone else's file counts as deleting it.
	if _, err := e.upload(bob, nil, "a.txt", "new", files.ConflictReplace); !errors.Is(err, files.ErrForbidden) {
		t.Fatalf("bob replacing alice's file: %v", err)
	}
	// Strangers see nothing, by id or by bucket.
	for _, err := range []error{
		func() error { _, err := e.svc.GetFile(e.ctx, "carol", f.ID); return err }(),
		func() error { _, err := e.svc.GetFolder(e.ctx, "carol", docs.ID); return err }(),
		func() error { _, err := e.svc.List(e.ctx, "carol", e.bucket, nil, "", 0); return err }(),
		func() error { _, err := e.svc.DownloadURL(e.ctx, carol, f.ID, false); return err }(),
		func() error { _, err := e.svc.DeleteFile(e.ctx, carol, f.ID, false); return err }(),
	} {
		if !errors.Is(err, files.ErrNotFound) {
			t.Fatalf("stranger: %v", err)
		}
	}
	// Read-only members can read but not write.
	if _, err := e.pool.Exec(e.ctx, `UPDATE "TeamSharedBucket" SET "permissions" = 'READ_ONLY'`); err != nil {
		t.Fatal(err)
	}
	if dl, err := e.svc.DownloadURL(e.ctx, bob, f.ID, true); err != nil || !strings.Contains(dl.URL, "inline=true") {
		t.Fatalf("read-only download = %+v, %v", dl, err)
	}
	if _, err := e.svc.CreateFolder(e.ctx, bob, e.bucket, nil, "Nope"); !errors.Is(err, files.ErrForbidden) {
		t.Fatalf("read-only create: %v", err)
	}

	// Delete for good: object gone, sizes back down.
	before := e.userTotal("alice")
	if _, err := e.svc.DeleteFile(e.ctx, alice, f.ID, true); err != nil || e.s3.has(f.Key) {
		t.Fatalf("delete: %v", err)
	}
	if after := e.userTotal("alice"); before == after {
		t.Fatalf("total unchanged: %s", after)
	}
	acts := strings.Join(e.auditActions(), ",")
	for _, a := range []string{"FOLDER_CREATE", "FILE_UPLOAD", "FILE_MOVE", "FOLDER_MOVE", "FILE_DOWNLOAD", "FILE_DELETE"} {
		if !strings.Contains(acts, a) {
			t.Errorf("audit missing %s: %s", a, acts)
		}
	}
}

func TestImportContinuesPastFolderMarkers(t *testing.T) {
	e := newPG(t, files.Options{ImportLimit: 1})
	e.s3.put("a//empty/", "")
	e.s3.put("z/file.txt", "hello")
	first, err := e.svc.Import(e.ctx, alice, e.bucket)
	if err != nil || !first.Truncated || first.Folders != 2 || first.Files != 0 {
		t.Fatalf("first batch: %+v, %v", first, err)
	}
	second, err := e.svc.Import(e.ctx, alice, e.bucket)
	if err != nil || second.Truncated || second.Folders != 1 || second.Files != 1 || second.Bytes != 5 {
		t.Fatalf("second batch: %+v, %v", second, err)
	}
	again, err := e.svc.Import(e.ctx, alice, e.bucket)
	if err != nil || again.Truncated || again.Files != 0 || again.Folders != 0 || again.Skipped != 2 || e.userTotal("alice") != "5" {
		t.Fatalf("repeat sync: %+v, %v", again, err)
	}
}

func TestImportKeepsStorageTimes(t *testing.T) {
	e := newPG(t, files.Options{})
	old := time.Date(2023, 5, 17, 9, 30, 0, 0, time.UTC)
	e.s3.putAt("photos/beach.jpg", "jpg", old)
	e.s3.putAt("future.txt", "f", time.Now().Add(48*time.Hour)) // a storage clock ahead of ours
	if rep, err := e.svc.Import(e.ctx, alice, e.bucket); err != nil || rep.Files != 2 || rep.Retimed != 0 {
		t.Fatalf("import = %+v, %v", rep, err)
	}
	stamp := func(key string) (created, updated time.Time) {
		t.Helper()
		if err := e.pool.QueryRow(e.ctx, `SELECT "createdAt", "updatedAt" FROM "File" WHERE "s3Key" = $1`, key).Scan(&created, &updated); err != nil {
			t.Fatal(err)
		}
		return created, updated
	}
	if c, u := stamp("photos/beach.jpg"); !c.Equal(old) || !u.Equal(old) {
		t.Fatalf("imported file times = %v / %v, want %v", c, u, old)
	}
	if c, _ := stamp("future.txt"); c.After(time.Now().Add(time.Minute)) {
		t.Fatalf("a future storage time was kept: %v", c)
	}

	// A file synced before times were kept was stamped with the sync time:
	// the next sync gives it its storage time back. A file uploaded through
	// the app, or changed since the sync, keeps its times.
	e.s3.putAt("earlier/sync.pdf", "pdf", old)
	e.s3.putAt("renamed.txt", "r", old)
	if _, err := e.svc.Import(e.ctx, alice, e.bucket); err != nil {
		t.Fatal(err)
	}
	synced := time.Now().UTC().Truncate(time.Millisecond)
	set := func(key string, created, updated time.Time) {
		t.Helper()
		if _, err := e.pool.Exec(e.ctx, `UPDATE "File" SET "createdAt" = $2, "updatedAt" = $3 WHERE "s3Key" = $1`, key, created, updated); err != nil {
			t.Fatal(err)
		}
	}
	set("earlier/sync.pdf", synced, synced)
	set("renamed.txt", synced, synced.Add(time.Second)) // renamed since the sync
	// Storage finished writing an uploaded file just before the app recorded it.
	up := e.mustUpload(alice, nil, "uploaded.txt", "u")
	e.s3.putAt(up.Key, "u", time.Now().Add(-2*time.Second))
	upCreated, upUpdated := stamp(up.Key)
	rep, err := e.svc.Import(e.ctx, alice, e.bucket)
	if err != nil || rep.Files != 0 || rep.Retimed != 1 {
		t.Fatalf("resync = %+v, %v", rep, err)
	}
	if c, u := stamp("earlier/sync.pdf"); !c.Equal(old) || !u.Equal(old) {
		t.Fatalf("earlier sync times = %v / %v, want %v", c, u, old)
	}
	if c, u := stamp(up.Key); !c.Equal(upCreated) || !u.Equal(upUpdated) {
		t.Fatalf("uploaded file was retimed: %v / %v", c, u)
	}
	if c, _ := stamp("renamed.txt"); !c.Equal(synced) {
		t.Fatalf("changed file was retimed: %v", c)
	}
	if again, _ := e.svc.Import(e.ctx, alice, e.bucket); again.Retimed != 0 {
		t.Fatalf("repeat resync = %+v", again)
	}
}

func TestDeleteFolderZipAndImport(t *testing.T) {
	e := newPG(t, files.Options{})
	top, _, _ := e.svc.EnsureFolder(e.ctx, alice, e.bucket, nil, "Trip")
	day, _, _ := e.svc.EnsureFolder(e.ctx, alice, e.bucket, &top.ID, "Day 1")
	stuck, _, _ := e.svc.EnsureFolder(e.ctx, alice, e.bucket, &top.ID, "stuck")
	e.mustUpload(alice, &top.ID, "plan.txt", "plan")
	e.mustUpload(alice, &day.ID, "a.jpg", "AAAA")
	e.mustUpload(alice, &stuck.ID, "locked.jpg", "LL")
	keep := e.mustUpload(alice, nil, "outside.txt", "o")

	// Zip streams everything below, with paths relative to the folder.
	var buf bytes.Buffer
	var zipName string
	if err := e.svc.WriteZip(e.ctx, alice, top.ID, func(name string) io.Writer { zipName = name; return &buf }); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, f := range zr.File {
		rc, _ := f.Open()
		b, _ := io.ReadAll(rc)
		rc.Close()
		got[f.Name] = string(b)
	}
	if zipName != "Trip.zip" || got["Trip/plan.txt"] != "plan" || got["Trip/Day 1/a.jpg"] != "AAAA" || got["Trip/stuck/locked.jpg"] != "LL" || len(got) != 3 {
		t.Fatalf("zip %s = %v", zipName, got)
	}

	// Delete the folder for good while one object can't be deleted: the
	// rest goes, and the folder waits in the trash with that file.
	e.s3.failRemove = "locked"
	res, err := e.svc.DeleteFolder(e.ctx, alice, top.ID, true)
	if err != nil || res.DeletedFiles != 2 || res.DeletedFolders != 0 || len(res.Failed) != 1 ||
		res.Failed[0].Path != "Trip/stuck/locked.jpg" || !res.Trashed {
		t.Fatalf("delete = %+v, %v", res, err)
	}
	if _, err := e.svc.GetFolder(e.ctx, "alice", top.ID); !errors.Is(err, files.ErrNotFound) {
		t.Fatalf("folder should be out of sight: %v", err)
	}
	if e.s3.has("Trip/plan.txt") || !e.s3.has("Trip/stuck/locked.jpg") {
		t.Fatal("objects after partial delete")
	}
	e.s3.failRemove = ""
	if res, err := e.svc.PurgeItem(e.ctx, alice, files.KindFolder, top.ID); err != nil || res.DeletedFiles != 1 || res.DeletedFolders != 3 {
		t.Fatalf("second delete = %+v, %v", res, err)
	}
	if e.userTotal("alice") != "1" {
		t.Fatalf("total = %s", e.userTotal("alice"))
	}

	// Import: objects put in the bucket by other tools.
	e.s3.put("imported/a.txt", "123")
	e.s3.put("imported/deep/b.pdf", "4567")
	e.s3.put("loose.bin", "8")
	e.s3.put("empty-dir/", "")
	e.s3.put("../escape.txt", "e")
	rep, err := e.svc.Import(e.ctx, alice, e.bucket)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Files != 4 || rep.Folders != 4 || rep.Skipped != 1 || rep.Bytes != 9 || rep.Truncated {
		t.Fatalf("import = %+v", rep)
	}
	root, _ := e.svc.List(e.ctx, "alice", e.bucket, nil, "", 0)
	var imported files.Folder
	for _, f := range root.Folders {
		if f.Name == "imported" {
			imported = f
		}
	}
	if imported.Size != 7 || imported.Items != 2 {
		t.Fatalf("imported folder = %+v (root %+v)", imported, root.Folders)
	}
	l, _ := e.svc.List(e.ctx, "alice", e.bucket, &imported.ID, "", 0)
	if len(l.Files) != 1 || l.Files[0].Type != "text/plain" || l.Files[0].Key != "imported/a.txt" {
		t.Fatalf("imported files = %+v", l.Files)
	}
	if again, _ := e.svc.Import(e.ctx, alice, e.bucket); again.Files != 0 || again.Skipped != 6 {
		t.Fatalf("second import = %+v", again)
	}
	if _, err := e.svc.Import(e.ctx, bob, e.bucket); !errors.Is(err, files.ErrForbidden) {
		t.Fatalf("read-write member import: %v", err)
	}
	// An uploaded file on top of import keeps working with the key layout.
	if f := e.mustUpload(alice, &imported.ID, "c.txt", "c"); f.Key != "imported/c.txt" {
		t.Fatalf("key = %q", f.Key)
	}
	_ = keep
}

// ---- v1 API over HTTP ----

type keyStore struct {
	auth.Store
	users map[string]auth.User
}

func (k keyStore) UserByAPIKeyHash(_ context.Context, h string) (auth.User, auth.APIKey, error) {
	if u, ok := k.users[h]; ok {
		return u, auth.APIKey{ID: "k"}, nil
	}
	return auth.User{}, auth.APIKey{}, auth.ErrNotFound
}

func TestV1API(t *testing.T) {
	e := newPG(t, files.Options{})
	const key = "flex_alice_v1_key_0000000000000000000"
	as := keyStore{users: map[string]auth.User{crypto.HashAPIKey(key): {ID: "alice", Email: "alice@example.com"}}}
	authH := auth.NewHandler(auth.NewService(as, auth.Options{Logger: quiet}), auth.HTTPOptions{Logger: quiet})
	h := server.New(server.Deps{Auth: authH, Files: files.NewHandler(e.svc, files.HTTPOptions{Logger: quiet}), Logger: quiet})
	do := func(method, path string, body any) (int, map[string]any) {
		t.Helper()
		var rd io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rd = bytes.NewReader(b)
		}
		r := httptest.NewRequest(method, "http://files.test"+path, rd)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("x-api-key", key)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}

	code, folder := do("POST", "/api/v1/folders", map[string]any{"name": "Docs", "s3CredentialId": e.bucket})
	if code != 200 || folder["name"] != "Docs" || folder["size"] != "0" || folder["s3CredentialId"] != e.bucket {
		t.Fatalf("v1 folder = %d %v", code, folder)
	}
	if code, again := do("POST", "/api/v1/folders", map[string]any{"name": "Docs", "s3CredentialId": e.bucket, "parentId": nil}); code != 200 || again["id"] != folder["id"] {
		t.Fatalf("find-or-create returned a new folder: %v", again)
	}

	code, up := do("POST", "/api/v1/files/upload-request", map[string]any{"fileName": "r.txt", "fileSize": 3, "contentType": "text/plain", "folderId": folder["id"]})
	if code != 200 || up["s3Key"] != "Docs/r.txt" || up["uploadUrl"] != "fake://put/Docs/r.txt" {
		t.Fatalf("upload-request = %d %v", code, up)
	}
	if code, _ := do("POST", "/api/v1/files/upload-request", map[string]any{"fileName": "r.txt", "fileSize": 3, "contentType": "text/plain", "folderId": folder["id"]}); code != 409 {
		t.Fatalf("duplicate upload-request = %d", code)
	}
	e.s3.put("Docs/r.txt", "abc")
	if code, done := do("POST", "/api/v1/files/upload-complete", map[string]any{"fileId": up["fileId"]}); code != 200 || done["fileId"] != up["fileId"] {
		t.Fatalf("upload-complete = %d %v", code, done)
	}

	code, list := do("GET", "/api/v1/buckets/"+e.bucket+"/files?folderId="+folder["id"].(string), nil)
	fl, _ := list["files"].([]any)
	if code != 200 || len(fl) != 1 || fl[0].(map[string]any)["size"] != "3" || fl[0].(map[string]any)["isShared"] != false {
		t.Fatalf("v1 list = %d %v", code, list)
	}
	fileID := up["fileId"].(string)
	if code, r := do("PATCH", "/api/v1/files/"+fileID, map[string]any{"name": "renamed.txt"}); code != 200 || r["name"] != "renamed.txt" {
		t.Fatalf("rename = %d %v", code, r)
	}
	if code, dl := do("GET", "/api/v1/files/"+fileID+"/download", nil); code != 200 || dl["fileName"] != "renamed.txt" || !strings.HasPrefix(dl["downloadUrl"].(string), "fake://get/Docs/r.txt") {
		t.Fatalf("download = %d %v", code, dl)
	}
	// v1 deletes go to the trash.
	if code, _ := do("DELETE", "/api/v1/files/"+fileID, nil); code != 200 || !e.s3.has("Docs/r.txt") {
		t.Fatalf("delete = %d", code)
	}
	if code, _ := do("GET", "/api/v1/files/"+fileID+"/download", nil); code != 404 {
		t.Fatalf("trashed file download = %d", code)
	}
	if code, _ := do("GET", "/api/v1/files/nope/download", nil); code != 404 {
		t.Fatalf("missing file = %d", code)
	}
	if code, _ := do("DELETE", "/api/v1/folders/"+folder["id"].(string), nil); code != 200 {
		t.Fatalf("delete folder = %d", code)
	}

	// v2 errors carry codes the UI can branch on.
	code, body := do("POST", "/api/v2/buckets/"+e.bucket+"/folders", map[string]any{"name": "a/b"})
	if code != 400 || body["code"] != "invalid" {
		t.Fatalf("v2 invalid = %d %v", code, body)
	}
	code, body = do("GET", "/api/v2/files/nope", nil)
	if code != 404 || body["code"] != "not_found" {
		t.Fatalf("v2 not found = %d %v", code, body)
	}
	code, body = do("POST", "/api/v2/buckets/"+e.bucket+"/uploads", map[string]any{"name": "x.txt", "size": 1})
	u, _ := body["upload"].(map[string]any)
	if code != 201 || u["mode"] != "single" || u["url"] == "" {
		t.Fatalf("v2 upload = %d %v", code, body)
	}
	if code, body = do("POST", "/api/v2/uploads/"+u["id"].(string)+"/complete", nil); code != 409 || body["code"] != "upload_incomplete" {
		t.Fatalf("v2 early complete = %d %v", code, body)
	}
	_ = http.StatusOK
}
