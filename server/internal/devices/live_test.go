package devices_test

// This test uses the disposable database and S3 service from scripts/test/integration.sh.
import (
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
	"path/filepath"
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
	backup "github.com/flexibuckets/flexibuckets/server/internal/sync/client"
	"github.com/minio/minio-go/v7"
)

type interrupted struct {
	*backup.API
	puts int
	fail bool
}

func (r *interrupted) Put(ctx context.Context, url string, src io.Reader, size int64) error {
	r.puts++
	if r.fail && r.puts == 2 {
		return errors.New("simulated interruption")
	}
	return r.API.Put(ctx, url, src, size)
}

func TestDeviceBackupLive(t *testing.T) {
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
	defer pool.Close()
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
	defer func() {
		for obj := range s3.ListObjects(ctx, name, minio.ListObjectsOptions{Recursive: true}) {
			_ = s3.RemoveObject(ctx, name, obj.Key, minio.RemoveObjectOptions{})
		}
		_ = s3.RemoveBucket(ctx, name)
	}()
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
		Devices: devices.NewHandler(pool, b, f, a, log, false).WithPublicURL(func() string { return "https://files.example.test" }), Logger: log}))
	defer ts.Close()
	request := func(method, path string, body any, token string, withSession bool, want int) []byte {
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
		if withSession {
			req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: session})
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
	var pairing struct {
		Code   string `json:"code"`
		Server string `json:"server"`
	}
	_ = json.Unmarshal(request("POST", "/api/v2/devices/pairings", nil, "", true, 201), &pairing)
	if pairing.Server != "https://files.example.test" {
		t.Fatalf("pairing server = %q, want the public URL", pairing.Server)
	}
	anon, _ := backup.NewAPI(ts.URL, "", true, 0)
	token, err := anon.Pair(ctx, pairing.Code, "Laptop", "windows")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = anon.Pair(ctx, pairing.Code, "Replay", "windows"); err == nil {
		t.Fatal("pairing code reused")
	}
	api, _ := backup.NewAPI(ts.URL, token, true, 0)
	request("GET", "/api/v2/buckets", nil, token, false, 401)
	var paired struct {
		Devices []devices.Device `json:"devices"`
	}
	if err := json.Unmarshal(request("GET", "/api/v2/devices", nil, "", true, 200), &paired); err != nil || len(paired.Devices) != 1 {
		t.Fatalf("paired devices: %+v, %v", paired, err)
	}
	scopePath := "/api/v2/devices/" + paired.Devices[0].ID
	request("PATCH", scopePath, map[string]any{"scope": []devices.Scope{}}, "", true, 204)
	if bs, err := api.Buckets(ctx); err != nil || len(bs) != 0 {
		t.Fatalf("empty device scope: %+v, %v", bs, err)
	}
	if _, err = api.Start(ctx, bucket.ID, "Backups/file", 1); err == nil {
		t.Fatal("empty device scope bypassed")
	}
	request("PATCH", scopePath, map[string]any{"scope": []devices.Scope{{BucketID: bucket.ID, Prefixes: []string{"Backups"}}}}, "", true, 204)
	if _, err = api.Start(ctx, bucket.ID, "Other/file", 1); err == nil {
		t.Fatal("device prefix scope bypassed")
	}
	policyPath := "/api/v2/devices/policies/" + bucket.ID
	request("PUT", policyPath, map[string]any{"prefixes": []string{}}, "", true, 204)
	if _, err = api.Start(ctx, bucket.ID, "Backups/file", 1); err == nil {
		t.Fatal("deny policy bypassed")
	}
	request("PUT", policyPath, map[string]any{"prefixes": []string{"Backups"}}, "", true, 204)
	if _, err = api.Start(ctx, bucket.ID, "Backups2/file", 1); err == nil {
		t.Fatal("prefix boundary bypassed")
	}
	if _, err = api.Start(ctx, bucket.ID, "Backups/../file", 1); err == nil {
		t.Fatal("path traversal accepted")
	}
	request("PUT", policyPath, map[string]any{"prefixes": []string{"Backups/Sub"}}, "", true, 204)
	if bs, err := api.Buckets(ctx); err != nil || len(bs) != 1 || len(bs[0].Prefixes) != 1 || bs[0].Prefixes[0] != "Backups/Sub" {
		t.Fatalf("effective scope: %+v, %v", bs, err)
	}
	request("PUT", policyPath, map[string]any{"prefixes": []string{"Backups"}}, "", true, 204)

	root := t.TempDir()
	content := bytes.Repeat([]byte("x"), 7<<20)
	if err = os.WriteFile(filepath.Join(root, "large.bin"), content, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(root, "zero.txt"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	state, err := backup.OpenState(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer state.Close()
	m, err := state.AddMapping(ctx, root, bucket.ID, "Backups")
	if err != nil {
		t.Fatal(err)
	}
	remote := &interrupted{API: api, fail: true}
	var failures []backup.Event
	engine := backup.NewEngine(state, remote, func(e backup.Event) {
		if e.Error {
			failures = append(failures, e)
		}
	})
	engine.Scan(ctx, []backup.Mapping{m})
	rec, ok, err := state.Get(ctx, m.ID, "large.bin")
	if err != nil || !ok || rec.UploadID == "" || len(failures) != 1 {
		t.Fatalf("checkpoint %+v, errors %+v, %v", rec, failures, err)
	}
	_ = json.Unmarshal(request("POST", "/api/v2/devices/pairings", nil, "", true, 201), &pairing)
	otherToken, err := anon.Pair(ctx, pairing.Code, "Other laptop", "macos")
	if err != nil {
		t.Fatal(err)
	}
	otherAPI, _ := backup.NewAPI(ts.URL, otherToken, true, 0)
	if _, err = otherAPI.Status(ctx, rec.UploadID); err == nil {
		t.Fatal("another device accessed the upload")
	}
	var otherList struct {
		Devices []devices.Device `json:"devices"`
	}
	_ = json.Unmarshal(request("GET", "/api/v2/devices", nil, "", true, 200), &otherList)
	for _, d := range otherList.Devices {
		if d.Name == "Other laptop" {
			request("DELETE", "/api/v2/devices/"+d.ID, nil, "", true, 204)
		}
	}
	request("PUT", policyPath, map[string]any{"prefixes": []string{}}, "", true, 204)
	if _, err = api.Status(ctx, rec.UploadID); err == nil {
		t.Fatal("policy change did not block an active upload")
	}
	request("PUT", policyPath, map[string]any{"prefixes": []string{"Backups"}}, "", true, 204)
	remote.fail = false
	engine.Scan(ctx, []backup.Mapping{m})
	rec, _, err = state.Get(ctx, m.ID, "large.bin")
	if err != nil || rec.UploadID != "" || rec.ETag == "" || len(failures) != 1 {
		t.Fatalf("resume failed: %+v %+v %v", rec, failures, err)
	}
	info, err := s3x.Stat(ctx, conn, "Backups/large.bin")
	if err != nil || info.Size != int64(len(content)) || rec.ETag != info.ETag {
		t.Fatalf("remote object: %+v %v", info, err)
	}
	if _, err = s3x.Stat(ctx, conn, "Backups/zero.txt"); err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(filepath.Join(root, "large.bin")); err != nil {
		t.Fatal(err)
	}
	engine.Scan(ctx, []backup.Mapping{m})
	if _, err = s3x.Stat(ctx, conn, "Backups/large.bin"); err != nil {
		t.Fatal("deletion propagated", err)
	}
	var list struct {
		Devices []devices.Device `json:"devices"`
	}
	_ = json.Unmarshal(request("GET", "/api/v2/devices", nil, "", true, 200), &list)
	var laptop *devices.Device
	for i := range list.Devices {
		if list.Devices[i].ID == paired.Devices[0].ID {
			laptop = &list.Devices[i]
		}
	}
	if laptop == nil || laptop.LastSeen == nil {
		t.Fatalf("device list: %+v", list)
	}
	request("DELETE", "/api/v2/devices/"+laptop.ID, nil, "", true, 204)
	if _, err = api.Buckets(ctx); err == nil {
		t.Fatal("revoked token still works")
	}

	// A shared bucket's team admin can manage its policy. Members cannot.
	if _, err = pool.Exec(ctx, `INSERT INTO "settings" ("id","allowSignups","updatedAt") VALUES ('current',true,now())`); err != nil {
		t.Fatal(err)
	}
	teamAdmin, err := authSvc.Register(ctx, "admin@example.test", "password123", "Team admin", auth.ClientMeta{})
	if err != nil {
		t.Fatal(err)
	}
	member, err := authSvc.Register(ctx, "member@example.test", "password123", "Member", auth.ClientMeta{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `INSERT INTO "Team" ("id","name","ownerId","updatedAt") VALUES ('test-team','Team',$1,now())`, teamAdmin.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `INSERT INTO "TeamMember" ("id","userId","teamId","role") VALUES ('admin-member',$1,'test-team','OWNER'),('regular-member',$2,'test-team','MEMBER')`, teamAdmin.ID, member.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `INSERT INTO "TeamSharedBucket" ("id","teamId","s3CredentialId","name","addedById","permissions") VALUES ('test-share','test-team',$1,'Shared',$2,'READ_WRITE')`, bucket.ID, user.ID); err != nil {
		t.Fatal(err)
	}
	_, session, err = authSvc.Login(ctx, member.Email, "password123", auth.ClientMeta{})
	if err != nil {
		t.Fatal(err)
	}
	request("PUT", policyPath, map[string]any{"prefixes": []string{"Shared"}}, "", true, 404)
	request("PATCH", scopePath, map[string]any{"scope": nil}, "", true, 403)
	_, session, err = authSvc.Login(ctx, teamAdmin.Email, "password123", auth.ClientMeta{})
	if err != nil {
		t.Fatal(err)
	}
	request("PUT", policyPath, map[string]any{"prefixes": []string{"Shared"}}, "", true, 204)
	var managed struct {
		Policies []struct {
			ID string `json:"id"`
		} `json:"policies"`
	}
	if err = json.Unmarshal(request("GET", "/api/v2/devices/policies", nil, "", true, 200), &managed); err != nil || len(managed.Policies) != 1 || managed.Policies[0].ID != bucket.ID {
		t.Fatalf("team policies: %+v, %v", managed, err)
	}
}
