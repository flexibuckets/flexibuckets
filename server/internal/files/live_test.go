package files_test

// End-to-end against Postgres and a real S3-compatible server, with real
// HTTP PUTs to the presigned URLs. Runs only when both are set:
//
//	FB_TEST_DATABASE_URL=postgres://postgres:test@localhost:55432/postgres?sslmode=disable
//	FB_TEST_S3_ENDPOINT=http://localhost:58333
//	FB_TEST_S3_ACCESS_KEY / FB_TEST_S3_SECRET_KEY  (default testadmin / testsecret)

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/minio/minio-go/v7"

	"github.com/flexibuckets/flexibuckets/server/internal/audit"
	"github.com/flexibuckets/flexibuckets/server/internal/buckets"
	"github.com/flexibuckets/flexibuckets/server/internal/crypto"
	"github.com/flexibuckets/flexibuckets/server/internal/db"
	"github.com/flexibuckets/flexibuckets/server/internal/files"
	"github.com/flexibuckets/flexibuckets/server/internal/s3x"
)

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func httpPut(t *testing.T, url string, body []byte, contentType string) string {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPut, url, bytes.NewReader(body))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		b, _ := io.ReadAll(res.Body)
		t.Fatalf("PUT %d: %s", res.StatusCode, b)
	}
	return res.Header.Get("ETag")
}

func httpGet(t *testing.T, url string) (string, http.Header) {
	t.Helper()
	res, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	if res.StatusCode != 200 {
		t.Fatalf("GET %d: %s", res.StatusCode, b)
	}
	return string(b), res.Header
}

func TestLiveUploadsAgainstRealS3(t *testing.T) {
	dbURL, s3URL := os.Getenv("FB_TEST_DATABASE_URL"), os.Getenv("FB_TEST_S3_ENDPOINT")
	if dbURL == "" || s3URL == "" {
		t.Skip("FB_TEST_DATABASE_URL and FB_TEST_S3_ENDPOINT not set; skipping live S3 test")
	}
	ak, sk := envOr("FB_TEST_S3_ACCESS_KEY", "testadmin"), envOr("FB_TEST_S3_SECRET_KEY", "testsecret")
	ctx := context.Background()

	ep, _ := s3x.NormaliseEndpoint(s3URL)
	conn := s3x.Conn{Endpoint: ep, Region: "us-east-1", Bucket: "fb-files", AccessKey: ak, SecretKey: sk}
	cl, err := s3x.Client(conn, 1)
	if err != nil {
		t.Fatal(err)
	}
	if ok, _ := cl.BucketExists(ctx, conn.Bucket); !ok {
		if err := cl.MakeBucket(ctx, conn.Bucket, minio.MakeBucketOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	// Start from an empty bucket.
	for o := range cl.ListObjects(ctx, conn.Bucket, minio.ListObjectsOptions{Recursive: true}) {
		_ = cl.RemoveObject(ctx, conn.Bucket, o.Key, minio.RemoveObjectOptions{})
	}
	if _, err := cl.PutObject(ctx, conn.Bucket, "existing/old.txt", strings.NewReader("old"), 3, minio.PutObjectOptions{}); err != nil {
		t.Fatal(err)
	}

	pool, err := db.Open(ctx, dbURL)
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
	if _, err := pool.Exec(ctx, `INSERT INTO "User" ("id", "email", "updatedAt") VALUES ('alice', 'alice@example.com', now())`); err != nil {
		t.Fatal(err)
	}
	cipher, _ := crypto.NewCipher(base64.StdEncoding.EncodeToString(make([]byte, 32)))
	bkt := buckets.NewService(buckets.NewPGStore(pool), cipher, buckets.Options{Logger: quiet})
	v, _, err := bkt.Create(ctx, buckets.Actor{UserID: "alice"}, buckets.Input{Bucket: conn.Bucket, Endpoint: s3URL, Region: "us-east-1", AccessKey: ak, SecretKey: sk})
	if err != nil {
		t.Fatal(err)
	}
	if v.HasObjects == nil || !*v.HasObjects {
		t.Fatal("connecting should detect existing/old.txt")
	}
	const mib = 1 << 20
	svc := files.NewService(files.NewPGStore(pool), bkt, files.Options{Audit: audit.NewPG(pool, quiet), Logger: quiet,
		MultipartThreshold: 6 * mib, MinPartSize: 5 * mib})
	before, err := svc.List(ctx, alice.UserID, v.ID, nil, "", 0)
	if err != nil || len(before.Folders)+len(before.Files) != 0 {
		t.Fatalf("connecting should not import anything without consent: %+v, %v", before, err)
	}

	// Single PUT straight to S3.
	folder, _, err := svc.EnsureFolder(ctx, alice, v.ID, nil, "Notes/2026")
	if err != nil {
		t.Fatal(err)
	}
	u, err := svc.StartUpload(ctx, alice, v.ID, files.UploadInput{FolderID: &folder.ID, Name: "hello world.txt", Size: 11})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CompleteUpload(ctx, alice, u.ID); err == nil {
		t.Fatal("complete before PUT should fail")
	}
	httpPut(t, u.URL, []byte("hello world"), "text/plain")
	f, err := svc.CompleteUpload(ctx, alice, u.ID)
	if err != nil || f.Size != 11 || f.Key != "Notes/2026/hello world.txt" {
		t.Fatalf("complete = %+v, %v", f, err)
	}
	dl, err := svc.DownloadURL(ctx, alice, f.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	body, hdr := httpGet(t, dl.URL)
	if body != "hello world" || !strings.Contains(hdr.Get("Content-Disposition"), "hello world.txt") {
		t.Fatalf("download = %q, %v", body, hdr)
	}

	// Multipart: 5 MiB + 2 MiB, uploaded through the part URLs, resumed.
	data := bytes.Repeat([]byte("0123456789abcdef"), 7*mib/16)
	m, err := svc.StartUpload(ctx, alice, v.ID, files.UploadInput{FolderID: &folder.ID, Name: "big.bin", Size: int64(len(data))})
	if err != nil || m.Mode != "multipart" || m.PartCount != 2 {
		t.Fatalf("multipart start = %+v, %v", m, err)
	}
	httpPut(t, m.Parts[0].URL, data[:5*mib], "")
	st, err := svc.UploadStatus(ctx, alice, m.ID)
	if err != nil || len(st.Uploaded) != 1 || st.Uploaded[0].Number != 1 {
		t.Fatalf("status = %+v, %v", st.Uploaded, err)
	}
	var ie *files.IncompleteError
	if _, err := svc.CompleteUpload(ctx, alice, m.ID); !errors.As(err, &ie) || len(ie.Missing) != 1 {
		t.Fatalf("early complete: %v", err)
	}
	re, err := svc.SignParts(ctx, alice, m.ID, []int{2})
	if err != nil {
		t.Fatal(err)
	}
	httpPut(t, re.Parts[0].URL, data[5*mib:], "")
	mf, err := svc.CompleteUpload(ctx, alice, m.ID)
	if err != nil || mf.Size != int64(len(data)) {
		t.Fatalf("multipart complete = %+v, %v", mf, err)
	}
	info, err := s3x.Stat(ctx, conn, mf.Key)
	if err != nil || info.Size != int64(len(data)) {
		t.Fatalf("stat = %+v, %v", info, err)
	}

	// Aborting a multipart upload removes it at the provider.
	a, _ := svc.StartUpload(ctx, alice, v.ID, files.UploadInput{Name: "abort.bin", Size: 10 * mib})
	if err := svc.AbortUpload(ctx, alice, a.ID); err != nil {
		t.Fatal(err)
	}

	// Zip of the folder, read back.
	var buf bytes.Buffer
	if err := svc.WriteZip(ctx, alice, *folder.ParentID, func(string) io.Writer { return &buf }); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil || len(zr.File) != 2 || zr.File[1].Name != "Notes/2026/hello world.txt" || zr.File[0].UncompressedSize64 != uint64(len(data)) {
		names := []string{}
		for _, f := range zr.File {
			names = append(names, f.Name)
		}
		t.Fatalf("zip = %v, %v", names, err)
	}

	// Import picks up the object put there by another tool.
	rep, err := svc.Import(ctx, alice, v.ID)
	if err != nil || rep.Files != 1 || rep.Skipped != 2 {
		t.Fatalf("import = %+v, %v", rep, err)
	}

	// Deleting the folder for good deletes its objects.
	res, err := svc.DeleteFolder(ctx, alice, *folder.ParentID, true)
	if err != nil || res.DeletedFiles != 2 || len(res.Failed) != 0 {
		t.Fatalf("delete = %+v, %v", res, err)
	}
	if _, err := s3x.Stat(ctx, conn, mf.Key); !errors.Is(err, s3x.ErrNoSuchKey) {
		t.Fatalf("object still there: %v", err)
	}
	if _, err := s3x.Stat(ctx, conn, "existing/old.txt"); err != nil {
		t.Fatalf("unrelated object touched: %v", err)
	}
	_ = time.Second
}
