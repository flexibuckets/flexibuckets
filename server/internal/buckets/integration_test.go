package buckets_test

// Integration tests against real Postgres and a real S3-compatible server
// (SeaweedFS or MinIO). They run only when these are set, and they wipe the
// public schema of the database:
//
//	FB_TEST_DATABASE_URL=postgres://postgres:test@localhost:55432/postgres?sslmode=disable
//	FB_TEST_S3_ENDPOINT=http://localhost:58333
//	FB_TEST_S3_ACCESS_KEY / FB_TEST_S3_SECRET_KEY  (admin keys; default testadmin / testsecret)

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"

	"github.com/flexibuckets/flexibuckets/server/internal/audit"
	"github.com/flexibuckets/flexibuckets/server/internal/buckets"
	"github.com/flexibuckets/flexibuckets/server/internal/crypto"
	"github.com/flexibuckets/flexibuckets/server/internal/db"
	"github.com/flexibuckets/flexibuckets/server/internal/s3x"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/minio/minio-go/v7"
)

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

var (
	testAK = envOr("FB_TEST_S3_ACCESS_KEY", "testadmin")
	testSK = envOr("FB_TEST_S3_SECRET_KEY", "testsecret")
)

func integrationEnv(t *testing.T) (*pgxpool.Pool, string) {
	t.Helper()
	dbURL, minioURL := os.Getenv("FB_TEST_DATABASE_URL"), os.Getenv("FB_TEST_S3_ENDPOINT")
	if dbURL == "" || minioURL == "" {
		t.Skip("FB_TEST_DATABASE_URL and FB_TEST_S3_ENDPOINT not set; skipping integration test")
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
	return pool, minioURL
}

func makeBucket(t *testing.T, endpoint, name string) {
	t.Helper()
	ep, err := s3x.NormaliseEndpoint(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	cl, err := s3x.Client(s3x.Conn{Endpoint: ep, Region: "us-east-1", AccessKey: testAK, SecretKey: testSK}, 1)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if ok, _ := cl.BucketExists(ctx, name); !ok {
		if err := cl.MakeBucket(ctx, name, minio.MakeBucketOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := cl.PutObject(ctx, name, "a/b.txt", strings.NewReader("hello"), 5, minio.PutObjectOptions{}); err != nil {
		t.Fatal(err)
	}
}

func TestS3xAgainstRealS3(t *testing.T) {
	_, minioURL := integrationEnv(t)
	makeBucket(t, minioURL, "fb-verify")
	ep, _ := s3x.NormaliseEndpoint(minioURL)
	good := s3x.Conn{Endpoint: ep, Region: "us-east-1", Bucket: "fb-verify", AccessKey: testAK, SecretKey: testSK}
	ctx := context.Background()

	if has, err := s3x.Verify(ctx, good); err != nil || !has {
		t.Fatalf("expected to detect nested object, hasObjects=%v, err=%v", has, err)
	}
	cases := map[string]s3x.Conn{
		"bad_secret_key": {Endpoint: ep, Region: "us-east-1", Bucket: "fb-verify", AccessKey: testAK, SecretKey: "wrong"},
		"bad_access_key": {Endpoint: ep, Region: "us-east-1", Bucket: "fb-verify", AccessKey: "nobody", SecretKey: testSK},
		"no_such_bucket": {Endpoint: ep, Region: "us-east-1", Bucket: "does-not-exist", AccessKey: testAK, SecretKey: testSK},
		"unreachable":    {Endpoint: "http://127.0.0.1:1", Region: "us-east-1", Bucket: "fb-verify", AccessKey: testAK, SecretKey: testSK},
	}
	for code, c := range cases {
		_, err := s3x.Verify(ctx, c)
		var se *s3x.Error
		if !errors.As(err, &se) || se.Code != code {
			t.Errorf("%s: got %v", code, err)
		}
	}

	u, err := s3x.MeasureUsage(ctx, good, 1000, 10e9)
	if err != nil || u.Objects != 1 || u.Bytes != 5 || u.Truncated {
		t.Fatalf("usage = %+v, %v", u, err)
	}
	if u, _ := s3x.MeasureUsage(ctx, good, 1, 10e9); !u.Truncated {
		t.Fatal("cap of 1 object should truncate")
	}

	// Some S3-compatible servers don't implement bucket CORS; either outcome must be clean.
	if err := s3x.SetCORS(ctx, good, []string{"https://files.example.com"}); err != nil {
		var se *s3x.Error
		if !errors.As(err, &se) || se.Code != "not_supported" {
			t.Fatalf("SetCORS: %v", err)
		}
		t.Logf("server does not support PutBucketCors: %v", se.Message)
	}
}

func TestPGStoreAndServiceAgainstRealDB(t *testing.T) {
	pool, minioURL := integrationEnv(t)
	makeBucket(t, minioURL, "fb-store")
	ctx := context.Background()
	cipher, _ := crypto.NewCipher(base64.StdEncoding.EncodeToString(make([]byte, 32)))
	store := buckets.NewPGStore(pool)
	svc := buckets.NewService(store, cipher, buckets.Options{Audit: audit.NewPG(pool, quiet), Logger: quiet, MaxBucketsPerUser: 5})

	if _, err := pool.Exec(ctx, `INSERT INTO "User" ("id", "email", "updatedAt") VALUES
		('alice', 'alice@example.com', now()), ('bob', 'bob@example.com', now())`); err != nil {
		t.Fatal(err)
	}
	alice := buckets.Actor{UserID: "alice", IP: "192.0.2.1"}
	in := buckets.Input{Bucket: "fb-store", Endpoint: minioURL, Region: "us-east-1", Provider: "minio", AccessKey: testAK, SecretKey: testSK}

	v, _, err := svc.Create(ctx, alice, in)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, _, err := svc.Create(ctx, buckets.Actor{UserID: "bob"}, in); !errors.Is(err, buckets.ErrDuplicate) {
		t.Fatalf("duplicate across users: %v", err)
	}

	// Stored row: encrypted keys, v1 hash, provider enum.
	var ak, hash, provider string
	if err := pool.QueryRow(ctx, `SELECT "accessKey", "credentialHash", "provider"::text FROM "S3Credential" WHERE "id" = $1`, v.ID).Scan(&ak, &hash, &provider); err != nil {
		t.Fatal(err)
	}
	if !crypto.IsEncrypted(ak) || hash != crypto.CredentialHash("fb-store", testAK, testSK) || provider != "MINIO" {
		t.Fatalf("row: ak=%q hash ok=%v provider=%q", ak[:8], hash == crypto.CredentialHash("fb-store", testAK, testSK), provider)
	}

	// Bob sees nothing until a team shares it.
	if l, _ := svc.List(ctx, "bob"); len(l) != 0 {
		t.Fatalf("bob list = %v", l)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO "Team" ("id", "name", "ownerId", "updatedAt") VALUES ('t1', 'Studio', 'alice', now());
		INSERT INTO "TeamMember" ("id", "userId", "teamId", "role") VALUES ('m1', 'alice', 't1', 'OWNER'), ('m2', 'bob', 't1', 'MEMBER');
		INSERT INTO "TeamSharedBucket" ("id", "teamId", "s3CredentialId", "name", "addedById", "permissions") VALUES ('s1', 't1', '`+v.ID+`', 'Studio files', 'alice', 'READ_ONLY');
	`); err != nil {
		t.Fatal(err)
	}
	l, err := svc.List(ctx, "bob")
	if err != nil || len(l) != 1 || l[0].Access.Role != "team" || l[0].Access.Permission != buckets.ReadOnly || l[0].Name != "Studio files" {
		t.Fatalf("bob list via team = %+v, %v", l, err)
	}
	if l, _ := svc.List(ctx, "alice"); len(l) != 1 || l[0].Access.Role != "owner" {
		t.Fatalf("alice list = %+v", l)
	}
	if err := svc.Delete(ctx, buckets.Actor{UserID: "bob"}, v.ID); !errors.Is(err, buckets.ErrForbidden) {
		t.Fatalf("bob delete: %v", err)
	}
	if u, err := svc.Usage(ctx, "bob", v.ID); err != nil || u.Objects < 1 {
		t.Fatalf("bob usage: %+v %v", u, err)
	}

	// Update: rotate to the same keys but a new region spelling; re-verified.
	region := "US-EAST-1"
	if _, err := svc.Update(ctx, alice, v.ID, buckets.Patch{Region: &region}); err != nil {
		t.Fatalf("update: %v", err)
	}
	bad := "wrong"
	if _, err := svc.Update(ctx, alice, v.ID, buckets.Patch{SecretKey: &bad}); err == nil {
		t.Fatal("update with bad secret should fail verification")
	}

	// Metadata hanging off the bucket, then disconnect.
	if _, err := pool.Exec(ctx, `
		INSERT INTO "Folder" ("id", "name", "userId", "s3CredentialId", "updatedAt") VALUES ('f1', 'a', 'alice', '`+v.ID+`', now());
		INSERT INTO "Folder" ("id", "name", "userId", "parentId", "s3CredentialId", "updatedAt") VALUES ('f2', 'b', 'alice', 'f1', '`+v.ID+`', now());
		INSERT INTO "File" ("id", "name", "type", "size", "s3Key", "userId", "folderId", "s3CredentialId", "updatedAt") VALUES ('x1', 'b.txt', 'text/plain', '5', 'a/b.txt', 'alice', 'f1', '`+v.ID+`', now());
		INSERT INTO "SharedFile" ("id", "fileId", "sharedById", "downloadUrl", "updatedAt") VALUES ('sf1', 'x1', 'alice', 'dl1', now());
		INSERT INTO "SharedFolder" ("id", "folderId", "sharedById", "downloadUrl", "updatedAt") VALUES ('sd1', 'f1', 'alice', 'dl2', now());
		INSERT INTO "PublicUploadLink" ("id", "userId", "s3CredentialId", "token", "updatedAt") VALUES ('p1', 'alice', '`+v.ID+`', 'tok', now());
	`); err != nil {
		t.Fatal(err)
	}
	if d, err := svc.Get(ctx, "alice", v.ID); err != nil || d.Counts.Files != 1 || d.Counts.Folders != 2 {
		t.Fatalf("counts = %+v, %v", d.Counts, err)
	}
	if err := svc.Delete(ctx, alice, v.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	var left int
	if err := pool.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM "S3Credential") + (SELECT count(*) FROM "File") + (SELECT count(*) FROM "Folder") +
		(SELECT count(*) FROM "SharedFile") + (SELECT count(*) FROM "SharedFolder") + (SELECT count(*) FROM "TeamSharedBucket") +
		(SELECT count(*) FROM "PublicUploadLink")`).Scan(&left); err != nil || left != 0 {
		t.Fatalf("rows left after disconnect = %d, %v", left, err)
	}
	// The object itself is untouched.
	ep, _ := s3x.NormaliseEndpoint(minioURL)
	if u, err := s3x.MeasureUsage(ctx, s3x.Conn{Endpoint: ep, Region: "us-east-1", Bucket: "fb-store", AccessKey: testAK, SecretKey: testSK}, 10, 10e9); err != nil || u.Objects != 1 {
		t.Fatalf("objects after disconnect = %+v, %v (must be untouched)", u, err)
	}

	var actions []string
	rows, _ := pool.Query(ctx, `SELECT "action"::text FROM "AuditLog" ORDER BY "createdAt", "id"`)
	for rows.Next() {
		var a string
		_ = rows.Scan(&a)
		actions = append(actions, a)
	}
	got := strings.Join(actions, ",")
	for _, want := range []string{"BUCKET_ADD", "BUCKET_UPDATE", "BUCKET_DELETE"} {
		if !strings.Contains(got, want) {
			t.Errorf("audit actions %s missing %s", got, want)
		}
	}
}
