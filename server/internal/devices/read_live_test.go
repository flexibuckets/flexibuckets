package devices_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/flexibuckets/flexibuckets/server/internal/audit"
	"github.com/flexibuckets/flexibuckets/server/internal/auth"
	"github.com/flexibuckets/flexibuckets/server/internal/buckets"
	"github.com/flexibuckets/flexibuckets/server/internal/crypto"
	"github.com/flexibuckets/flexibuckets/server/internal/db"
	"github.com/flexibuckets/flexibuckets/server/internal/devices"
	"github.com/flexibuckets/flexibuckets/server/internal/files"
	"github.com/flexibuckets/flexibuckets/server/internal/s3x"
	"github.com/flexibuckets/flexibuckets/server/internal/server"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/minio/minio-go/v7"
)

// liveUser is a registered user with a login session, plus handles later tests reuse.
type liveUser struct {
	ID, Email, Session string
	BucketID           string // the owner's registered MinIO bucket
	BucketName         string
	Pool               *pgxpool.Pool
	Auth               *auth.Service
}

// liveEnv resets the disposable database, creates a MinIO bucket and one registered
// owner, and serves the full API. request sends a call with an optional device
// bearer token and/or session cookie and fails the test unless the status is want.
func liveEnv(t *testing.T) (*httptest.Server, liveUser, func(method, path string, body any, token, session string, want int) []byte) {
	t.Helper()
	database, s3url := os.Getenv("FB_TEST_DATABASE_URL"), os.Getenv("FB_TEST_S3_ENDPOINT")
	if database == "" || s3url == "" {
		t.Skip("requires disposable PostgreSQL and S3")
	}
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	pool, err := db.Open(ctx, database)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err = pool.Exec(ctx, `DROP SCHEMA public CASCADE; CREATE SCHEMA public`); err != nil {
		t.Fatal(err)
	}
	if err = db.Migrate(ctx, pool, log); err != nil {
		t.Fatal(err)
	}
	ak, sk := os.Getenv("FB_TEST_S3_ACCESS_KEY"), os.Getenv("FB_TEST_S3_SECRET_KEY")
	if ak == "" {
		ak = "testadmin"
	}
	if sk == "" {
		sk = "testsecret"
	}
	endpoint, err := s3x.NormaliseEndpoint(s3url)
	if err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("fb-device-%d", time.Now().UnixNano())
	conn := s3x.Conn{Endpoint: endpoint, Region: "us-east-1", Bucket: name, AccessKey: ak, SecretKey: sk}
	s3, err := s3x.Client(conn, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err = s3.MakeBucket(ctx, name, minio.MakeBucketOptions{Region: "us-east-1"}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for obj := range s3.ListObjects(ctx, name, minio.ListObjectsOptions{Recursive: true}) {
			_ = s3.RemoveObject(ctx, name, obj.Key, minio.RemoveObjectOptions{})
		}
		_ = s3.RemoveBucket(ctx, name)
	})
	cipher, _ := crypto.NewCipher(base64.StdEncoding.EncodeToString(make([]byte, 32)))
	a := audit.NewPG(pool, log)
	authSvc := auth.NewService(auth.NewPGStore(pool), auth.Options{Logger: log})
	user, err := authSvc.Register(ctx, "owner@example.test", "password123", "Owner", auth.ClientMeta{})
	if err != nil {
		t.Fatal(err)
	}
	_, session, err := authSvc.Login(ctx, user.Email, "password123", auth.ClientMeta{})
	if err != nil {
		t.Fatal(err)
	}
	b := buckets.NewService(buckets.NewPGStore(pool), cipher, buckets.Options{Audit: a, Logger: log})
	bucket, _, err := b.Create(ctx, buckets.Actor{UserID: user.ID}, buckets.Input{Bucket: name, Endpoint: s3url, Region: "us-east-1", AccessKey: ak, SecretKey: sk})
	if err != nil {
		t.Fatal(err)
	}
	f := files.NewService(files.NewPGStore(pool), b, files.Options{Audit: a, Logger: log, MultipartThreshold: 6 << 20, MinPartSize: 5 << 20})
	ts := httptest.NewServer(server.New(server.Deps{Auth: auth.NewHandler(authSvc, auth.HTTPOptions{Logger: log}),
		Buckets: buckets.NewHandler(b, buckets.HTTPOptions{Logger: log}), Files: files.NewHandler(f, files.HTTPOptions{Logger: log}),
		Devices: devices.NewHandler(pool, b, f, a, log, false), Logger: log}))
	t.Cleanup(ts.Close)
	request := func(method, path string, body any, token, sess string, want int) []byte {
		t.Helper()
		var data []byte
		if body != nil {
			data, _ = json.Marshal(body)
		}
		req, _ := http.NewRequest(method, ts.URL+path, bytes.NewReader(data))
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if sess != "" {
			req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: sess})
			req.Header.Set("Origin", ts.URL)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		out, _ := io.ReadAll(res.Body)
		if res.StatusCode != want {
			t.Fatalf("%s %s: %d %s", method, path, res.StatusCode, out)
		}
		return out
	}
	return ts, liveUser{ID: user.ID, Email: user.Email, Session: session, BucketID: bucket.ID, BucketName: name, Pool: pool, Auth: authSvc}, request
}

func TestDeviceReadGrantLive(t *testing.T) {
	_, owner, request := liveEnv(t)
	ctx := context.Background()
	var pairing struct {
		Code string `json:"code"`
	}
	_ = json.Unmarshal(request("POST", "/api/v2/devices/pairings", nil, "", owner.Session, 201), &pairing)
	var paired struct {
		ID    string `json:"id"`
		Token string `json:"token"`
	}
	_ = json.Unmarshal(request("POST", "/api/v2/device/pair", map[string]string{"code": pairing.Code, "name": "Pixel", "platform": "android"}, "", "", 201), &paired)

	type me struct {
		ID, Name, Platform, UserEmail string
		CanRead                       bool
	}
	getMe := func() me {
		var m me
		if err := json.Unmarshal(request("GET", "/api/v2/device/me", nil, paired.Token, "", 200), &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	if m := getMe(); m.ID != paired.ID || m.Name != "Pixel" || m.Platform != "android" || m.CanRead || m.UserEmail != "owner@example.test" {
		t.Fatalf("me: %+v", m)
	}
	var list struct {
		Devices []devices.Device `json:"devices"`
	}
	_ = json.Unmarshal(request("GET", "/api/v2/devices", nil, "", owner.Session, 200), &list)
	if len(list.Devices) != 1 || list.Devices[0].CanRead {
		t.Fatalf("list: %+v", list)
	}
	request("PATCH", "/api/v2/devices/"+paired.ID+"/read", map[string]any{}, "", owner.Session, 400)
	request("PATCH", "/api/v2/devices/"+paired.ID+"/read", map[string]any{"canRead": true}, "", owner.Session, 204)
	if !getMe().CanRead {
		t.Fatal("read grant not applied")
	}

	if _, err := owner.Pool.Exec(ctx, `INSERT INTO "settings" ("id","allowSignups","updatedAt") VALUES ('current',true,now())`); err != nil {
		t.Fatal(err)
	}
	other, err := owner.Auth.Register(ctx, "other@example.test", "password123", "Other", auth.ClientMeta{})
	if err != nil {
		t.Fatal(err)
	}
	_, otherSession, err := owner.Auth.Login(ctx, other.Email, "password123", auth.ClientMeta{})
	if err != nil {
		t.Fatal(err)
	}
	request("PATCH", "/api/v2/devices/"+paired.ID+"/read", map[string]any{"canRead": false}, "", otherSession, 404)
	if !getMe().CanRead {
		t.Fatal("another user revoked the grant")
	}

	// Audit entries are written asynchronously, so poll briefly.
	waitAudit := func(action string) {
		t.Helper()
		for i := 0; i < 50; i++ {
			var n int
			_ = owner.Pool.QueryRow(ctx, `SELECT count(*) FROM "AuditLog" WHERE "action"=$1::"AuditAction" AND "resourceId"=$2`, action, paired.ID).Scan(&n)
			if n > 0 {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatalf("no %s audit entry", action)
	}
	waitAudit("DEVICE_READ_GRANT")
	request("PATCH", "/api/v2/devices/"+paired.ID+"/read", map[string]any{"canRead": false}, "", owner.Session, 204)
	waitAudit("DEVICE_READ_REVOKE")

	request("DELETE", "/api/v2/device/me", nil, paired.Token, "", 204)
	if got := string(request("GET", "/api/v2/device/me", nil, paired.Token, "", 401)); got != "{\"error\":\"Device token is invalid or revoked\"}\n" && got != `{"error":"Device token is invalid or revoked"}` {
		t.Fatalf("revoked body: %q", got)
	}
	waitAudit("DEVICE_REVOKED")
	request("PATCH", "/api/v2/devices/"+paired.ID+"/read", map[string]any{"canRead": true}, "", owner.Session, 404)
}
