package files_test

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/flexibuckets/flexibuckets/server/internal/auth"
	"github.com/flexibuckets/flexibuckets/server/internal/crypto"
	"github.com/flexibuckets/flexibuckets/server/internal/files"
	"github.com/flexibuckets/flexibuckets/server/internal/server"
)

const (
	aliceKey = "flex_alice_share_key_000000000000000"
	bobKey   = "flex_bob_share_key_00000000000000000"
)

type client struct {
	t *testing.T
	h http.Handler
}

func (e *pgEnv) client() client {
	as := keyStore{users: map[string]auth.User{
		crypto.HashAPIKey(aliceKey): {ID: "alice", Email: "alice@example.com"},
		crypto.HashAPIKey(bobKey):   {ID: "bob", Email: "bob@example.com"},
	}}
	authH := auth.NewHandler(auth.NewService(as, auth.Options{Logger: quiet}), auth.HTTPOptions{Logger: quiet})
	return client{t: e.t, h: server.New(server.Deps{Auth: authH, Files: files.NewHandler(e.svc, files.HTTPOptions{Logger: quiet}), Logger: quiet})}
}

func (c client) do(key, method, path string, body any) *httptest.ResponseRecorder {
	c.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	r := httptest.NewRequest(method, "http://files.test"+path, rd)
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	if key != "" {
		r.Header.Set("X-API-Key", key)
	}
	r.RemoteAddr = "198.51.100.7:1234"
	w := httptest.NewRecorder()
	c.h.ServeHTTP(w, r)
	return w
}

func (c client) json(key, method, path string, body any, want int) map[string]any {
	c.t.Helper()
	w := c.do(key, method, path, body)
	if w.Code != want {
		c.t.Fatalf("%s %s = %d, want %d: %s", method, path, w.Code, want, w.Body)
	}
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return out
}

func TestShareLinks(t *testing.T) {
	e := newPG(t, files.Options{PublicURL: "https://drive.example"})
	c := e.client()
	trip, _, _ := e.svc.EnsureFolder(e.ctx, alice, e.bucket, nil, "Trip")
	day, _, _ := e.svc.EnsureFolder(e.ctx, alice, e.bucket, &trip.ID, "Day 1")
	other, _, _ := e.svc.EnsureFolder(e.ctx, alice, e.bucket, nil, "Other")
	photo := e.mustUpload(alice, &day.ID, "a.jpg", "AAAA")
	notes := e.mustUpload(alice, &trip.ID, "b.txt", "bb")
	secret := e.mustUpload(alice, &other.ID, "secret.txt", "s")

	// Share a file; no expiry unless asked.
	s := c.json(aliceKey, "PUT", "/api/v2/files/"+notes.ID+"/share", nil, 200)["share"].(map[string]any)
	token := s["token"].(string)
	if len(token) != 22 || s["url"] != "https://drive.example/s/"+token || s["expiresAt"] != nil || s["kind"] != "file" {
		t.Fatalf("share = %v", s)
	}
	// Sharing again keeps the link; an expiry can be set and removed.
	again := c.json(aliceKey, "PUT", "/api/v2/files/"+notes.ID+"/share", map[string]any{"expiresAt": time.Now().Add(48 * time.Hour)}, 200)["share"].(map[string]any)
	if again["token"] != token || again["expiresAt"] == nil {
		t.Fatalf("re-share = %v", again)
	}
	if kept := c.json(aliceKey, "PUT", "/api/v2/files/"+notes.ID+"/share", nil, 200)["share"].(map[string]any); kept["expiresAt"] == nil {
		t.Fatalf("re-share without a body dropped the expiry: %v", kept)
	}
	if w := c.do(aliceKey, "PUT", "/api/v2/files/"+notes.ID+"/share", map[string]any{"expiresAt": time.Now().Add(-time.Hour)}); w.Code != 400 {
		t.Fatalf("past expiry = %d", w.Code)
	}

	// Anyone with the token, no sign-in. Nothing internal leaks.
	w := c.do("", "GET", "/api/v2/public/shares/"+token, nil)
	if w.Code != 200 || w.Header().Get("X-Robots-Tag") == "" {
		t.Fatalf("public open = %d %s", w.Code, w.Body)
	}
	// Look for the internal field names: a bare "s3" also matches random ids such as "cds3…".
	for _, leak := range []string{"Trip/b.txt", `"alice"`, e.bucket, `"s3Key"`, `"s3CredentialId"`, `"key"`} {
		if strings.Contains(w.Body.String(), leak) {
			t.Errorf("public share leaks %q: %s", leak, w.Body)
		}
	}
	dl := c.json("", "GET", "/api/v2/public/shares/"+token+"/download", nil, 200)
	if !strings.HasPrefix(dl["url"].(string), "fake://get/Trip/b.txt?name=b.txt") {
		t.Fatalf("public download = %v", dl)
	}
	if w := c.do("", "GET", "/api/v2/public/shares/"+token+"/download?redirect=1", nil); w.Code != 302 {
		t.Fatalf("redirect = %d", w.Code)
	}
	if w := c.do("", "GET", "/api/v2/public/shares/"+token+"/download?fileId="+secret.ID, nil); w.Code != 404 {
		t.Fatalf("other file through a file link = %d", w.Code)
	}
	var downloaded string
	_ = e.pool.QueryRow(e.ctx, `SELECT "downloadedSize" FROM "SharedFile" WHERE "downloadUrl" = $1`, token).Scan(&downloaded)
	if downloaded != "4" { // two downloads of 2 bytes
		t.Fatalf("downloadedSize = %q", downloaded)
	}

	// Folder link: everything below Trip, nothing outside it.
	fs := c.json(aliceKey, "PUT", "/api/v2/folders/"+trip.ID+"/share", map[string]any{}, 200)["share"].(map[string]any)
	ftoken := fs["token"].(string)
	l := c.json("", "GET", "/api/v2/public/shares/"+ftoken+"/items", nil, 200)
	if l["folder"].(map[string]any)["name"] != "Trip" || len(l["folders"].([]any)) != 1 || len(l["files"].([]any)) != 1 {
		t.Fatalf("folder link root = %v", l)
	}
	sub := c.json("", "GET", "/api/v2/public/shares/"+ftoken+"/items?folderId="+day.ID, nil, 200)
	if p := sub["path"].([]any); len(p) != 2 || p[0].(map[string]any)["name"] != "Trip" {
		t.Fatalf("path inside link = %v", sub["path"])
	}
	for _, path := range []string{
		"/api/v2/public/shares/" + ftoken + "/items?folderId=" + other.ID,
		"/api/v2/public/shares/" + ftoken + "/download?fileId=" + secret.ID,
		"/api/v2/public/shares/" + ftoken + "/zip?folderId=" + other.ID,
	} {
		if w := c.do("", "GET", path, nil); w.Code != 404 {
			t.Fatalf("%s escaped the shared folder: %d", path, w.Code)
		}
	}
	if d := c.json("", "GET", "/api/v2/public/shares/"+ftoken+"/download?fileId="+photo.ID, nil, 200); d["name"] != "a.jpg" {
		t.Fatalf("file inside folder link = %v", d)
	}
	zw := c.do("", "GET", "/api/v2/public/shares/"+ftoken+"/zip", nil)
	zr, err := zip.NewReader(bytes.NewReader(zw.Body.Bytes()), int64(zw.Body.Len()))
	if err != nil {
		t.Fatalf("zip: %v (%d)", err, zw.Code)
	}
	var names []string
	for _, f := range zr.File {
		names = append(names, f.Name)
	}
	sort.Strings(names)
	if strings.Join(names, ",") != "Trip/Day 1/a.jpg,Trip/b.txt" {
		t.Fatalf("zip names = %v", names)
	}

	// Owners see their links; the listing on the folder shows the token too.
	if sh := c.json(aliceKey, "GET", "/api/v2/shares", nil, 200)["shares"].([]any); len(sh) != 2 {
		t.Fatalf("my shares = %v", sh)
	}
	if d, _ := e.svc.GetFolder(e.ctx, "alice", trip.ID); d.Share == nil || d.Share.Token != ftoken {
		t.Fatalf("folder share field = %+v", d.Share)
	}

	// Expiry: 410; v1's "infinite" flag overrides a stale expiry.
	if _, err := e.pool.Exec(e.ctx, `UPDATE "SharedFolder" SET "expiresAt" = now() - interval '1 day', "isSharedInfinitely" = false`); err != nil {
		t.Fatal(err)
	}
	if b := c.json("", "GET", "/api/v2/public/shares/"+ftoken, nil, 410); b["code"] != "expired" {
		t.Fatalf("expired = %v", b)
	}
	if _, err := e.pool.Exec(e.ctx, `UPDATE "SharedFolder" SET "isSharedInfinitely" = true`); err != nil {
		t.Fatal(err)
	}
	c.json("", "GET", "/api/v2/public/shares/"+ftoken, nil, 200)

	// Bob (team, read-write) can't turn off Alice's link; Alice can.
	if w := c.do(bobKey, "DELETE", "/api/v2/files/"+notes.ID+"/share", nil); w.Code != 403 {
		t.Fatalf("bob unshare = %d", w.Code)
	}
	if w := c.do(aliceKey, "DELETE", "/api/v2/files/"+notes.ID+"/share", nil); w.Code != 204 {
		t.Fatalf("alice unshare = %d", w.Code)
	}
	c.json("", "GET", "/api/v2/public/shares/"+token, nil, 404)
	var isShared bool
	_ = e.pool.QueryRow(e.ctx, `SELECT "isShared" FROM "File" WHERE "id" = $1`, notes.ID).Scan(&isShared)
	if isShared {
		t.Fatal("File.isShared still set after unsharing")
	}

	// A link stops working when the person who made it loses access.
	bs := c.json(bobKey, "PUT", "/api/v2/files/"+photo.ID+"/share", nil, 200)["share"].(map[string]any)
	btoken := bs["token"].(string)
	c.json("", "GET", "/api/v2/public/shares/"+btoken, nil, 200)
	if _, err := e.pool.Exec(e.ctx, `DELETE FROM "TeamMember" WHERE "userId" = 'bob'`); err != nil {
		t.Fatal(err)
	}
	c.json("", "GET", "/api/v2/public/shares/"+btoken, nil, 404)
	// Signing in is needed to share.
	if w := c.do("", "PUT", "/api/v2/files/"+photo.ID+"/share", nil); w.Code != 401 {
		t.Fatalf("anonymous share = %d", w.Code)
	}
}

func TestV1ShareLinksKeepWorking(t *testing.T) {
	e := newPG(t, files.Options{})
	c := e.client()
	f := e.mustUpload(alice, nil, "old.pdf", "pdf!")
	dir, _ := e.svc.CreateFolder(e.ctx, alice, e.bucket, nil, "Old folder")
	// Links as v1 stored them: a 6-character token, and a folder link holding
	// a whole page URL (v1's /api/share-folder did that).
	if _, err := e.pool.Exec(e.ctx, `
		INSERT INTO "SharedFile" ("id", "fileId", "sharedById", "downloadUrl", "expiresAt", "updatedAt")
			VALUES ('sf1', '`+f.ID+`', 'alice', 'k3x9a1', now() + interval '1 day', now());
		INSERT INTO "SharedFolder" ("id", "folderId", "sharedById", "downloadUrl", "updatedAt")
			VALUES ('sd1', '`+dir.ID+`', 'alice', 'https://old.example/shared/folder/V1_nano-id_abc', now());`); err != nil {
		t.Fatal(err)
	}
	if w := c.do("", "GET", "/api/download/k3x9a1", nil); w.Code != 302 || !strings.HasPrefix(w.Header().Get("Location"), "fake://get/old.pdf") {
		t.Fatalf("v1 download = %d %s", w.Code, w.Header().Get("Location"))
	}
	info := c.json("", "GET", "/api/v1/shared/k3x9a1", nil, 200)
	if info["downloadUrl"] != "k3x9a1" || info["file"].(map[string]any)["name"] != "old.pdf" {
		t.Fatalf("v1 shared info = %v", info)
	}
	if o := c.json("", "GET", "/api/v2/public/shares/V1_nano-id_abc", nil, 200)["share"].(map[string]any); o["name"] != "Old folder" {
		t.Fatalf("v1 folder URL token = %v", o)
	}
	// "_" in the token must not act as a wildcard.
	c.json("", "GET", "/api/v2/public/shares/V1Xnano-id_abc", nil, 404)

	// v1 API share endpoints, v1 shapes.
	row := c.json(aliceKey, "POST", "/api/v1/files/"+f.ID+"/share", map[string]any{"expiresInHours": 2}, 200)
	if row["fileId"] != f.ID || row["downloadUrl"] != "k3x9a1" || row["isSharedInfinitely"] != false {
		t.Fatalf("v1 file share (keeps the existing link) = %v", row)
	}
	frow := c.json(aliceKey, "POST", "/api/v1/folders/"+dir.ID+"/share", map[string]any{"isInfinite": true}, 200)
	if frow["folderId"] != dir.ID || frow["expiresAt"] != nil || frow["isSharedInfinitely"] != true {
		t.Fatalf("v1 folder share = %v", frow)
	}
}

func TestUnknownTokensAreRateLimited(t *testing.T) {
	e := newPG(t, files.Options{})
	c := e.client()
	for i := 0; i < 60; i++ {
		if w := c.do("", "GET", "/api/v2/public/shares/nope"+strings.Repeat("x", i%5), nil); w.Code != 404 {
			t.Fatalf("miss %d = %d", i, w.Code)
		}
	}
	if w := c.do("", "GET", "/api/v2/public/shares/nopeagain", nil); w.Code != 429 || w.Header().Get("Retry-After") == "" {
		t.Fatalf("after 60 misses = %d", w.Code)
	}
	if w := c.do("", "GET", "/api/v2/public/shares/../../etc", nil); w.Code == 200 {
		t.Fatal("odd token accepted")
	}
}
