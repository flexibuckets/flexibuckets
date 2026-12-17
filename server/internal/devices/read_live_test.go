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
	"strings"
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
	"github.com/flexibuckets/flexibuckets/server/internal/teams"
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

func TestDeviceBrowseLive(t *testing.T) {
	_, owner, request := liveEnv(t)
	ctx := context.Background()
	const base = "/api/v2/device/browse"
	const copy403 = "Reading is turned off for this device"
	const notFound = `{"error":"File or folder not found"}` + "\n"

	// The owner's device, paired but without a read grant yet.
	var pairing struct{ Code string }
	_ = json.Unmarshal(request("POST", "/api/v2/devices/pairings", nil, "", owner.Session, 201), &pairing)
	var paired struct{ ID, Token string }
	_ = json.Unmarshal(request("POST", "/api/v2/device/pair", map[string]string{"code": pairing.Code, "name": "Pixel", "platform": "android"}, "", "", 201), &paired)
	tok := paired.Token

	// Seed the owner's bucket through the session API: docs/a.txt plus three root files.
	upload := func(session, bucket string, folder *string, name, content string) {
		t.Helper()
		var up struct {
			Upload struct{ ID, URL string }
		}
		_ = json.Unmarshal(request("POST", "/api/v2/buckets/"+bucket+"/uploads",
			map[string]any{"folderId": folder, "name": name, "size": len(content), "type": "text/plain"}, "", session, 201), &up)
		req, _ := http.NewRequest("PUT", up.Upload.URL, strings.NewReader(content))
		res, err := http.DefaultClient.Do(req)
		if err != nil || res.StatusCode/100 != 2 {
			t.Fatalf("put %s: %v %v", name, err, res)
		}
		res.Body.Close()
		request("POST", "/api/v2/uploads/"+up.Upload.ID+"/complete", nil, "", session, 200)
	}
	var docs struct{ Folder struct{ ID string } }
	_ = json.Unmarshal(request("POST", "/api/v2/buckets/"+owner.BucketID+"/folders", map[string]string{"name": "docs"}, "", owner.Session, 201), &docs)
	upload(owner.Session, owner.BucketID, &docs.Folder.ID, "a.txt", "hello")
	var a struct{ ID string }
	{
		var l struct{ Files []struct{ ID, Name string } }
		_ = json.Unmarshal(request("GET", "/api/v2/buckets/"+owner.BucketID+"/items?folderId="+docs.Folder.ID, nil, "", owner.Session, 200), &l)
		a.ID = l.Files[0].ID
	}

	// A second user with a team bucket shared READ_ONLY to the owner and a private bucket.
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
	ak, sk := os.Getenv("FB_TEST_S3_ACCESS_KEY"), os.Getenv("FB_TEST_S3_SECRET_KEY")
	if ak == "" {
		ak = "testadmin"
	}
	if sk == "" {
		sk = "testsecret"
	}
	endpoint, err := s3x.NormaliseEndpoint(os.Getenv("FB_TEST_S3_ENDPOINT"))
	if err != nil {
		t.Fatal(err)
	}
	addBucket := func(name string) string {
		t.Helper()
		name = fmt.Sprintf("%s-%d", name, time.Now().UnixNano())
		s3, err := s3x.Client(s3x.Conn{Endpoint: endpoint, Region: "us-east-1", Bucket: name, AccessKey: ak, SecretKey: sk}, 1)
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
		var out struct{ Bucket struct{ ID string } }
		_ = json.Unmarshal(request("POST", "/api/v2/buckets", map[string]string{"bucket": name, "endpoint": os.Getenv("FB_TEST_S3_ENDPOINT"),
			"region": "us-east-1", "accessKey": ak, "secretKey": sk}, "", otherSession, 201), &out)
		return out.Bucket.ID
	}
	teamBucket, privateBucket := addBucket("fb-team"), addBucket("fb-priv")
	upload(otherSession, teamBucket, nil, "t.txt", "team")
	upload(otherSession, privateBucket, nil, "secret.txt", "secret")
	var secretID string
	{
		var l struct{ Files []struct{ ID, Name string } }
		_ = json.Unmarshal(request("GET", "/api/v2/buckets/"+privateBucket+"/items", nil, "", otherSession, 200), &l)
		secretID = l.Files[0].ID
	}
	ts2 := teams.NewService(owner.Pool, teams.Options{Audit: audit.Nop{}})
	team, err := ts2.Create(ctx, buckets.Actor{UserID: other.ID}, teams.Input{Name: ptr("Crew")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = ts2.AddMember(ctx, buckets.Actor{UserID: other.ID}, team.ID, teams.AddInput{Email: owner.Email}); err != nil {
		t.Fatal(err)
	}
	if _, err = ts2.ShareBucket(ctx, buckets.Actor{UserID: other.ID}, team.ID, teamBucket, teams.BucketInput{Name: ptr("Team files"), Permission: buckets.ReadOnly}); err != nil {
		t.Fatal(err)
	}

	t.Run("old device without grant", func(t *testing.T) {
		for _, c := range [][2]string{{"GET", base + "/buckets"}, {"GET", base + "/buckets/" + owner.BucketID}, {"POST", base + "/files/" + a.ID + "/download"}, {"POST", base + "/files/" + a.ID + "/preview"}} {
			got := string(request(c[0], c[1], nil, tok, "", 403))
			if got != `{"error":"`+copy403+`"}`+"\n" {
				t.Fatalf("%s %s: %s", c[0], c[1], got)
			}
		}
	})
	request("PATCH", "/api/v2/devices/"+paired.ID+"/read", map[string]any{"canRead": true}, "", owner.Session, 204)

	list := func(bucket, query string, want int) (out struct {
		Folder  *struct{ ID, Name string }
		Path    []struct{ ID, Name string }
		Folders []struct{ ID, Name string }
		Files   []struct{ ID, Name string }
		Next    string
	}) {
		t.Helper()
		_ = json.Unmarshal(request("GET", base+"/buckets/"+bucket+query, nil, tok, "", want), &out)
		return
	}
	t.Run("lists readable buckets", func(t *testing.T) {
		var out struct {
			Buckets []struct{ ID, Name, Permission string }
		}
		_ = json.Unmarshal(request("GET", base+"/buckets", nil, tok, "", 200), &out)
		got := map[string]string{}
		for _, b := range out.Buckets {
			got[b.ID] = b.Name + ":" + b.Permission
		}
		if got[owner.BucketID] != owner.BucketName+":FULL_ACCESS" || got[teamBucket] != "Team files:READ_ONLY" || got[privateBucket] != "" {
			t.Fatalf("buckets: %v", got)
		}
	})
	t.Run("root and folder listing", func(t *testing.T) {
		root := list(owner.BucketID, "", 200)
		if len(root.Folders) != 1 || root.Folders[0].Name != "docs" {
			t.Fatalf("root: %+v", root)
		}
		in := list(owner.BucketID, "?folder="+docs.Folder.ID, 200)
		if len(in.Files) != 1 || in.Files[0].Name != "a.txt" || len(in.Path) != 1 || in.Path[0].Name != "docs" {
			t.Fatalf("docs: %+v", in)
		}
	})
	t.Run("paging", func(t *testing.T) {
		for _, n := range []string{"p1.txt", "p2.txt", "p3.txt"} {
			upload(owner.Session, owner.BucketID, nil, n, n)
		}
		first := list(owner.BucketID, "?limit=2", 200)
		if len(first.Files) != 2 || first.Next == "" {
			t.Fatalf("first page: %+v", first)
		}
		second := list(owner.BucketID, "?limit=2&cursor="+first.Next, 200)
		if len(second.Files) != 1 || second.Next != "" {
			t.Fatalf("second page: %+v", second)
		}
	})
	t.Run("preview and copy never replace the original", func(t *testing.T) {
		request("POST", base+"/files/"+a.ID+"/preview", nil, tok, "", 200)
		request("POST", base+"/files/"+secretID+"/preview", nil, tok, "", 404)
		var previews, downloads int
		for i := 0; i < 50 && previews == 0; i++ {
			time.Sleep(50 * time.Millisecond)
			if err := owner.Pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE "action"='FILE_PREVIEW'),
				count(*) FILTER (WHERE "action"='FILE_DOWNLOAD') FROM "AuditLog" WHERE "userAgent" LIKE $1`,
				"%device "+paired.ID).Scan(&previews, &downloads); err != nil {
				t.Fatal(err)
			}
		}
		if previews != 1 || downloads != 0 {
			t.Fatalf("preview audit: %d previews, %d downloads", previews, downloads)
		}
		var up struct{ Upload files.Upload }
		for _, name := range []string{"a.txt", "fresh.txt"} {
			data := request("POST", "/api/v2/device/uploads/copy", map[string]any{
				"bucketId": owner.BucketID, "path": "docs/" + name, "size": 1, "type": "text/plain",
			}, tok, "", 201)
			if err := json.Unmarshal(data, &up); err != nil {
				t.Fatal(err)
			}
			u := up.Upload
			if u.Replace || u.FileID == a.ID || !strings.HasPrefix(u.Key, "docs/") || !strings.Contains(u.Key, u.FileID) {
				t.Fatal("copy did not reserve a fresh object in the selected folder")
			}
			if name == "a.txt" && u.Name != "a (1).txt" {
				t.Fatalf("copy name = %q", u.Name)
			}
			request("DELETE", "/api/v2/device/uploads/"+u.ID, nil, tok, "", 204)
		}
	})
	t.Run("download", func(t *testing.T) {
		var d struct{ URL, Name string }
		_ = json.Unmarshal(request("POST", base+"/files/"+a.ID+"/download", nil, tok, "", 200), &d)
		if d.URL == "" || d.Name != "a.txt" {
			t.Fatalf("download: %+v", d)
		}
		res, err := http.Get(d.URL)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if b, _ := io.ReadAll(res.Body); string(b) != "hello" {
			t.Fatalf("bytes: %q", b)
		}
		for i := 0; i < 50; i++ {
			var n int
			_ = owner.Pool.QueryRow(ctx, `SELECT count(*) FROM "AuditLog" WHERE "action"='FILE_DOWNLOAD'::"AuditAction" AND "userAgent" LIKE $1`, "%device "+paired.ID).Scan(&n)
			if n > 0 {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatal("no device FILE_DOWNLOAD audit entry")
	})
	t.Run("cross bucket folder", func(t *testing.T) {
		list(teamBucket, "?folder="+docs.Folder.ID, 404)
	})
	t.Run("other user's file", func(t *testing.T) {
		if got := string(request("POST", base+"/files/"+secretID+"/download", nil, tok, "", 404)); got != notFound {
			t.Fatal(got)
		}
		if got := string(request("GET", base+"/buckets/"+privateBucket, nil, tok, "", 404)); got != notFound {
			t.Fatal(got)
		}
	})
	t.Run("lost team access", func(t *testing.T) {
		list(teamBucket, "", 200)
		if err := ts2.RemoveMember(ctx, buckets.Actor{UserID: other.ID}, team.ID, owner.ID); err != nil {
			t.Fatal(err)
		}
		if got := string(request("GET", base+"/buckets/"+teamBucket, nil, tok, "", 404)); got != notFound {
			t.Fatal(got)
		}
	})
	t.Run("revoked", func(t *testing.T) {
		request("DELETE", "/api/v2/device/me", nil, tok, "", 204)
		got := string(request("GET", base+"/buckets", nil, tok, "", 401))
		if got != `{"error":"Device token is invalid or revoked"}`+"\n" {
			t.Fatal(got)
		}
	})
}

func ptr[T any](v T) *T { return &v }

// A pairing code can carry full app access, so the phone can browse as soon as it pairs.
func TestPairingWithFullAccessLive(t *testing.T) {
	_, owner, request := liveEnv(t)
	ctx := context.Background()
	pairAs := func(body any) (id, token string) {
		var pairing struct{ Code string }
		_ = json.Unmarshal(request("POST", "/api/v2/devices/pairings", body, "", owner.Session, 201), &pairing)
		var paired struct{ ID, Token string }
		_ = json.Unmarshal(request("POST", "/api/v2/device/pair", map[string]string{"code": pairing.Code, "name": "Pixel", "platform": "android"}, "", "", 201), &paired)
		return paired.ID, paired.Token
	}
	canRead := func(token string) bool {
		var m struct{ CanRead bool }
		_ = json.Unmarshal(request("GET", "/api/v2/device/me", nil, token, "", 200), &m)
		return m.CanRead
	}
	full, fullToken := pairAs(map[string]any{"canRead": true})
	if !canRead(fullToken) {
		t.Fatal("full app access not granted at pairing")
	}
	request("GET", "/api/v2/device/browse/buckets", nil, fullToken, "", 200)
	if _, token := pairAs(map[string]any{"canRead": false}); canRead(token) {
		t.Fatal("canRead false still granted access")
	}
	if _, token := pairAs(nil); canRead(token) {
		t.Fatal("a code without a choice must stay upload-only")
	}
	var grants int
	for i := 0; i < 50 && grants == 0; i++ {
		time.Sleep(50 * time.Millisecond)
		if err := owner.Pool.QueryRow(ctx, `SELECT count(*) FROM "AuditLog" WHERE "action"='DEVICE_READ_GRANT' AND "resourceId"=$1`, full).Scan(&grants); err != nil {
			t.Fatal(err)
		}
	}
	if grants != 1 {
		t.Fatalf("read grant audit rows = %d", grants)
	}
}
