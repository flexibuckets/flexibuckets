package stats_test

import (
	"context"
	"encoding/base64"
	"io"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/flexibuckets/flexibuckets/server/internal/buckets"
	"github.com/flexibuckets/flexibuckets/server/internal/crypto"
	"github.com/flexibuckets/flexibuckets/server/internal/db"
	"github.com/flexibuckets/flexibuckets/server/internal/s3x"
	"github.com/flexibuckets/flexibuckets/server/internal/stats"
)

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

type okS3 struct{}

func (okS3) Verify(context.Context, s3x.Conn) (bool, error)     { return false, nil }
func (okS3) Usage(context.Context, s3x.Conn) (s3x.Usage, error) { return s3x.Usage{}, nil }
func (okS3) SetCORS(context.Context, s3x.Conn, []string) error  { return nil }

func TestStats(t *testing.T) {
	url := os.Getenv("FB_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("FB_TEST_DATABASE_URL not set; skipping Postgres test")
	}
	ctx := context.Background()
	pool, err := db.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := pool.Exec(ctx, `DROP SCHEMA public CASCADE; CREATE SCHEMA public`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx, pool, quiet); err != nil {
		t.Fatal(err)
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO "User" ("id", "email", "isAdmin", "totalDownloadedSize", "updatedAt") VALUES
		('ann', 'ann@example.com', true, '700', now()), ('ben', 'ben@example.com', false, '0', now())`)
	cipher, _ := crypto.NewCipher(base64.StdEncoding.EncodeToString(make([]byte, 32)))
	bkt := buckets.NewService(buckets.NewPGStore(pool), cipher, buckets.Options{S3: okS3{}, Logger: quiet})
	mk := func(user, name string) string {
		v, _, err := bkt.Create(ctx, buckets.Actor{UserID: user}, buckets.Input{Bucket: name, Endpoint: "http://localhost:9",
			Region: "us-east-1", AccessKey: "AKIA" + name, SecretKey: "s"})
		if err != nil {
			t.Fatal(err)
		}
		return v.ID
	}
	photos, docs, bens := mk("ann", "photos"), mk("ann", "docs"), mk("ben", "bens")
	now := time.Now().UTC()
	old := now.AddDate(0, -2, 0)
	file := func(id, user, bucket, size string, created time.Time, trashed bool) {
		var tr any
		if trashed {
			tr = now
		}
		exec(`INSERT INTO "File" ("id", "name", "type", "size", "s3Key", "userId", "s3CredentialId", "createdAt", "updatedAt", "trashedAt")
			VALUES ($1, $1, 'text/plain', $2, $1, $3, $4, $5, $5, $6)`, id, size, user, bucket, created, tr)
	}
	file("p1", "ann", photos, "100", now, false)
	file("p2", "ann", photos, "200", old, false)
	file("p3", "ann", photos, "50", now, true)
	file("p4", "ben", photos, "1000", now, false) // ben uploaded into ann's bucket
	file("d1", "ann", docs, "-5", now, false)     // v1 junk size counts as 0
	file("b1", "ben", bens, "9", now, false)
	exec(`INSERT INTO "Folder" ("id", "name", "userId", "s3CredentialId", "updatedAt") VALUES ('f1', 'A', 'ann', $1, now()), ('f2', 'B', 'ann', $2, now())`, photos, docs)
	exec(`INSERT INTO "SharedFile" ("id", "fileId", "sharedById", "downloadUrl", "updatedAt") VALUES ('s1', 'p1', 'ann', 'x', now()), ('s2', 'p3', 'ann', 'y', now())`)
	exec(`INSERT INTO "PublicUploadLink" ("id", "userId", "s3CredentialId", "token", "currentFileCount", "updatedAt") VALUES ('u1', 'ann', $1, 'tok', 3, now())`, photos)
	exec(`INSERT INTO "Team" ("id", "name", "ownerId", "updatedAt") VALUES ('t', 'T', 'ben', now())`)
	exec(`INSERT INTO "TeamMember" ("id", "userId", "teamId", "role") VALUES ('m1', 'ben', 't', 'OWNER'), ('m2', 'ann', 't', 'MEMBER')`)
	exec(`INSERT INTO "TeamSharedBucket" ("id", "teamId", "s3CredentialId", "name", "addedById") VALUES ('x', 't', $1, 'Ben''s', 'ben')`, bens)

	svc := stats.NewService(pool, "test", nil)
	u, err := svc.User(ctx, "ann")
	if err != nil {
		t.Fatal(err)
	}
	if u.Buckets.Owned != 2 || u.Buckets.Shared != 1 || u.Files != 4 || u.Folders != 2 || u.Bytes != 1300 ||
		u.Trash != (stats.Count{Files: 1, Bytes: 50}) {
		t.Fatalf("totals = %+v", u)
	}
	if u.Uploaded != (stats.Count{Files: 3, Bytes: 300}) || u.UploadedLast30 != (stats.Count{Files: 2, Bytes: 100}) {
		t.Fatalf("uploaded = %+v / %+v", u.Uploaded, u.UploadedLast30)
	}
	// The link to the trashed file doesn't count.
	if u.Shares.Links != 1 || u.Shares.DownloadedBytes != 700 || u.UploadLinks.Links != 1 || u.UploadLinks.FilesReceived != 3 ||
		u.Teams.Member != 1 || u.Teams.Owned != 0 {
		t.Fatalf("activity = %+v", u)
	}
	// Both buckets can be created in the same millisecond, so their order isn't fixed: find them by name.
	byName := map[string]stats.Bucket{}
	for _, b := range u.PerBucket {
		byName[b.Name] = b
	}
	if len(u.PerBucket) != 2 || byName["photos"].Files != 3 || byName["photos"].Bytes != 1300 ||
		byName["docs"].Files != 1 || byName["docs"].Bytes != 0 {
		t.Fatalf("per bucket = %+v", u.PerBucket)
	}
	empty, err := svc.User(ctx, "nobody")
	if err != nil || empty.PerBucket == nil || empty.Files != 0 {
		t.Fatalf("empty = %+v, %v", empty, err)
	}

	i, err := svc.Instance(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if i.Users != 2 || i.Admins != 1 || i.Buckets != 3 || i.Files != 5 || i.Folders != 2 || i.Bytes != 1309 ||
		i.Trash.Files != 1 || i.UploadedLast30.Files != 4 || i.Teams != 1 || i.ShareLinks != 2 || i.UploadLinks != 1 ||
		i.DatabaseBytes <= 0 || i.Version != "test" {
		t.Fatalf("instance = %+v", i)
	}
}
