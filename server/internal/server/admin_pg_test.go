package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/flexibuckets/flexibuckets/server/internal/audit"
	"github.com/flexibuckets/flexibuckets/server/internal/auth"
	"github.com/flexibuckets/flexibuckets/server/internal/backup"
	"github.com/flexibuckets/flexibuckets/server/internal/buckets"
	"github.com/flexibuckets/flexibuckets/server/internal/crypto"
	"github.com/flexibuckets/flexibuckets/server/internal/db"
	"github.com/flexibuckets/flexibuckets/server/internal/server"
	"github.com/flexibuckets/flexibuckets/server/internal/settings"
	"github.com/flexibuckets/flexibuckets/server/internal/site"
	"github.com/flexibuckets/flexibuckets/server/internal/system"
)

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

func TestAdminRoutes(t *testing.T) {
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
	var ghCalls atomic.Int32
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ghCalls.Add(1)
		_, _ = io.WriteString(w, `{"tag_name":"v2.0.01","body":"notes","published_at":"2026-12-01T00:00:00Z","html_url":"https://example.com/r"}`)
	}))
	defer gh.Close()

	updaterDir := t.TempDir()
	pub := site.New("http://env.test")
	traefik := t.TempDir()
	authSvc := auth.NewService(auth.NewPGStore(pool), auth.Options{Logger: quiet, PublicURLFn: pub.URL})
	lg := audit.NewPG(pool, quiet)
	var syncMu sync.Mutex
	var synced [][]string
	failNext := false
	syncCount := func() int { syncMu.Lock(); defer syncMu.Unlock(); return len(synced) }
	syncCORS := func(_ context.Context, origins []string, reason string) ([]buckets.CORSSync, error) {
		syncMu.Lock()
		defer syncMu.Unlock()
		synced = append(synced, origins)
		r := []buckets.CORSSync{{BucketID: "b1", Applied: true, Origins: origins}, {BucketID: "b2", Skipped: true}}
		if failNext {
			r = append(r, buckets.CORSSync{BucketID: "b3", Error: "bucket offline"})
		}
		return r, nil
	}
	newSettings := func() *settings.Handler {
		return settings.NewHandler(pool, settings.Options{Server: settings.Server{Version: "2.0.0"}, Audit: lg, Logger: quiet,
			Domain: settings.DomainOptions{Site: pub, TraefikDir: traefik, TraefikService: "http://app:3000", ServerIP: "203.0.113.9", SyncCORS: syncCORS}})
	}
	settingsHTTP := newSettings()
	cipher, _ := crypto.NewCipher("a2tra2tra2tra2tra2tra2tra2tra2tra2tra2tra2s=")
	h := server.New(server.Deps{
		Auth:     auth.NewHandler(authSvc, auth.HTTPOptions{Logger: quiet, PublicURLs: pub.Origins}),
		Settings: settingsHTTP,
		System:   system.NewHandler(pool, system.Options{Version: "2.0.0", UpdateCheck: true, ReleasesURL: gh.URL, Logger: quiet,
			UpdaterDir: updaterDir, Audit: lg}),
		Audit:    audit.NewHandler(pool, quiet),
		Backup:   backup.NewHandler(backup.NewService(pool, backup.Options{Cipher: cipher, Audit: lg, Logger: quiet})),
		Logger:   quiet,
	})
	app := httptest.NewServer(h) // the "domain" for the reachability check
	defer app.Close()

	reg := func(email string) string {
		if _, err := authSvc.Register(ctx, email, "correct horse battery", "", auth.ClientMeta{}); err != nil {
			t.Fatal(err)
		}
		_, tok, err := authSvc.Login(ctx, email, "correct horse battery", auth.ClientMeta{IP: "10.0.0.1"})
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	ann := reg("ann@example.com")
	_, _ = pool.Exec(ctx, `UPDATE "settings" SET "allowSignups" = true`)
	_, _ = pool.Exec(ctx, `INSERT INTO "settings" ("id", "allowSignups", "updatedAt") VALUES ('default', true, now()) ON CONFLICT ("id") DO UPDATE SET "allowSignups" = true`)
	ben := reg("ben@example.com")
	cy := reg("cy@example.com") // a team owner who isn't an instance admin
	key := "flex_adminRoutesKey00000000000000000"
	_, _ = pool.Exec(ctx, `INSERT INTO "ApiKey" ("id", "name", "hashedKey", "userId") SELECT 'k', 'k', $1, "id" FROM "User" WHERE "email" = 'ann@example.com'`, crypto.HashAPIKey(key))

	do := func(cred, method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://fb.test"+path, bytes.NewBufferString(body))
		r.Header.Set("Content-Type", "application/json")
		if strings.HasPrefix(cred, "flex_") {
			r.Header.Set("Authorization", "Bearer "+cred)
		} else if cred != "" {
			r.AddCookie(&http.Cookie{Name: auth.CookieName, Value: cred})
			r.Header.Set("Origin", "http://fb.test")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	want := func(w *httptest.ResponseRecorder, code int) map[string]any {
		t.Helper()
		if w.Code != code {
			t.Fatalf("= %d, want %d: %s", w.Code, code, w.Body)
		}
		out := map[string]any{}
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return out
	}

	// Health: public and short; details for admins.
	if b := want(do("", "GET", "/api/health", ""), 200); b["status"] != "ok" || b["database"] != "ok" || len(b) != 3 {
		t.Fatalf("health = %v", b)
	}
	want(do("", "GET", "/api/v2/admin/health", ""), 401)
	want(do(ben, "GET", "/api/v2/admin/health", ""), 403)
	if hl := want(do(ann, "GET", "/api/v2/admin/health", ""), 200)["health"].(map[string]any); hl["database"].(map[string]any)["schemaVersion"] == float64(0) {
		t.Fatalf("details = %v", hl)
	}
	// Updates: newer release found, then cached.
	rel := want(do(ann, "GET", "/api/v2/admin/updates", ""), 200)["release"].(map[string]any)
	want(do(ann, "GET", "/api/v2/admin/updates?force=1", ""), 200) // forced within a minute: still cached
	if rel["updateAvailable"] != true || rel["latestVersion"] != "2.0.01" || ghCalls.Load() != 1 {
		t.Fatalf("release = %v (calls %d)", rel, ghCalls.Load())
	}
	if how, _ := rel["howToUpdate"].(string); !strings.Contains(how, "APP_VERSION") {
		t.Fatalf("missing pinned version instructions: %q", how)
	}
	want(do(ben, "GET", "/api/v2/admin/updates", ""), 403)

	// Upgrades go through the updater's folder, only to the latest release,
	// and only while the updater's heartbeat is fresh.
	if u := rel["updater"].(map[string]any); u["installed"] != true || u["running"] != false {
		t.Fatalf("updater before heartbeat = %v", u)
	}
	want(do(ann, "POST", "/api/v2/admin/updates/apply", `{"version":"2.0.01"}`), 503)
	beat := func(state string) {
		b := `{"state":"` + state + `","version":"2.0.01","heartbeat":"` + time.Now().UTC().Format(time.RFC3339) + `"}`
		if err := os.WriteFile(filepath.Join(updaterDir, "status.json"), []byte(b), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	beat("idle")
	want(do(ann, "POST", "/api/v2/admin/updates/apply", `{"version":"2.0.00"}`), 409)
	want(do(ann, "POST", "/api/v2/admin/updates/apply", `{"version":"../../etc"}`), 409)
	want(do(ben, "POST", "/api/v2/admin/updates/apply", `{"version":"2.0.01"}`), 403)
	want(do(ann, "POST", "/api/v2/admin/updates/apply", `{"version":"2.0.01"}`), 202)
	if b, err := os.ReadFile(filepath.Join(updaterDir, "request")); err != nil || string(b) != "2.0.01\n" {
		t.Fatalf("request = %q, %v", b, err)
	}
	want(do(ann, "POST", "/api/v2/admin/updates/apply", `{"version":"2.0.01"}`), 409) // still waiting
	_ = os.Remove(filepath.Join(updaterDir, "request"))
	beat("restarting")
	if u := want(do(ann, "GET", "/api/v2/admin/updates/status", ""), 200)["updater"].(map[string]any); u["state"] != "restarting" || u["running"] != true {
		t.Fatalf("status = %v", u)
	}
	want(do(ann, "POST", "/api/v2/admin/updates/apply", `{"version":"2.0.01"}`), 409) // busy
	var upgrades int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM "AuditLog" WHERE "action" = 'SYSTEM_UPGRADE'`).Scan(&upgrades)
	if upgrades != 1 {
		t.Fatalf("SYSTEM_UPGRADE audit entries = %d", upgrades)
	}

	// Automatic upgrades: off by default, an hour in UTC.
	if a := want(do(ann, "GET", "/api/v2/admin/updates/auto", ""), 200)["autoUpgrade"].(map[string]any); a["enabled"] != false || a["hour"] != float64(3) {
		t.Fatalf("auto default = %v", a)
	}
	want(do(ann, "PUT", "/api/v2/admin/updates/auto", `{"enabled":true,"hour":24}`), 400)
	want(do(ben, "PUT", "/api/v2/admin/updates/auto", `{"enabled":true,"hour":4}`), 403)
	want(do(ann, "PUT", "/api/v2/admin/updates/auto", `{"enabled":true,"hour":4}`), 200)
	if a := want(do(ann, "GET", "/api/v2/admin/updates/auto", ""), 200)["autoUpgrade"].(map[string]any); a["enabled"] != true || a["hour"] != float64(4) {
		t.Fatalf("auto saved = %v", a)
	}

	// Domain: validation, saving, the Traefik route, the live URL.
	want(do(ann, "PUT", "/api/v2/settings/domain", `{"domain":"not a domain"}`), 400)
	want(do(ann, "PUT", "/api/v2/settings/domain", `{"domain":"files.example.com/path"}`), 400)
	want(do(ben, "PUT", "/api/v2/settings/domain", `{"domain":"files.example.com"}`), 403)
	want(do(key, "PUT", "/api/v2/settings/domain", `{"domain":"files.example.com"}`), 403)
	d := want(do(ann, "PUT", "/api/v2/settings/domain", `{"domain":"https://Files.Example.com/"}`), 200)["domain"].(map[string]any)
	if d["domain"] != "files.example.com" || d["effectiveUrl"] != "https://files.example.com" || d["proxy"].(map[string]any)["written"] != true {
		t.Fatalf("domain = %v", d)
	}
	route, _ := os.ReadFile(filepath.Join(traefik, "config.yml"))
	if !strings.Contains(string(route), "Host(`files.example.com`)") || !strings.Contains(string(route), "certResolver: letsencrypt") ||
		!strings.Contains(string(route), `"http://app:3000"`) {
		t.Fatalf("traefik route:\n%s", route)
	}
	if pub.URL() != "https://files.example.com" {
		t.Fatalf("site = %q", pub.URL())
	}
	// Every bucket's CORS rule got the new origin (and PUBLIC_URL).
	cs := d["cors"].(map[string]any)
	if len(synced) != 1 || !slices.Equal(synced[0], []string{"https://files.example.com", "http://env.test"}) ||
		cs["applied"] != float64(1) || cs["skipped"] != float64(1) || cs["failed"] != float64(0) {
		t.Fatalf("cors sync = %v (%v)", cs, synced)
	}
	if g := want(do(ann, "GET", "/api/v2/settings/domain", ""), 200)["domain"].(map[string]any); g["serverIp"] != "203.0.113.9" {
		t.Fatalf("serverIp = %v", g["serverIp"])
	}
	// Free IP domains are ordinary host names to the parser.
	for _, d := range []string{"203-0-113-9.sslip.io", "203-0-113-9.nip.io", "203-0-113-9.traefik.me"} {
		if host, _, err := settings.ParseDomain(d, true); err != nil || host != d {
			t.Fatalf("ParseDomain(%q) = %q, %v", d, host, err)
		}
	}
	if g := want(do(ann, "GET", "/api/v2/settings/domain", ""), 200)["domain"].(map[string]any); g["cors"].(map[string]any)["url"] != "https://files.example.com" {
		t.Fatalf("stored sync = %v", g["cors"])
	}
	// A failed bucket leaves the URL unsynced, so the next start retries.
	failNext = true
	want(do(ann, "PUT", "/api/v2/settings/domain", `{"domain":"files2.example.com"}`), 200)
	var syncedURL string
	_ = pool.QueryRow(ctx, `SELECT "corsSyncedUrl" FROM "settings" WHERE "id" = 'default'`).Scan(&syncedURL)
	if syncedURL != "https://files.example.com" {
		t.Fatalf("synced url after a failure = %q", syncedURL)
	}
	before := syncCount()
	syncMu.Lock()
	failNext = false
	syncMu.Unlock()
	if err := newSettings().InitDomain(ctx); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 100 && syncCount() == before; i++ {
		time.Sleep(20 * time.Millisecond)
	}
	if syncCount() != before+1 || synced[before][0] != "https://files2.example.com" {
		t.Fatalf("start-up retry = %v", synced)
	}
	if b := want(do(ann, "POST", "/api/v2/settings/domain/cors-sync", ""), 200)["cors"].(map[string]any); b["reason"] != "run by an admin" {
		t.Fatalf("manual sync = %v", b)
	}
	want(do(ben, "POST", "/api/v2/settings/domain/cors-sync", ""), 403)
	want(do(ann, "PUT", "/api/v2/settings/domain", `{"domain":"files.example.com"}`), 200)
	// The new origin is accepted for cookie requests; the old one too.
	r := httptest.NewRequest("PATCH", "http://internal:3000/api/v2/settings", strings.NewReader(`{}`))
	r.AddCookie(&http.Cookie{Name: auth.CookieName, Value: ann})
	r.Header.Set("Origin", "https://files.example.com")
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	want(w, 200)
	// Plain http with a port: no TLS in the route, Host without the port.
	want(do(ann, "PUT", "/api/v2/settings/domain", `{"domain":"nas.lan:8080","https":false}`), 200)
	route, _ = os.ReadFile(filepath.Join(traefik, "config.yml"))
	if !strings.Contains(string(route), "Host(`nas.lan`)") || strings.Contains(string(route), "tls") || pub.URL() != "http://nas.lan:8080" {
		t.Fatalf("http route:\n%s", route)
	}

	// Check: the domain that serves this app is recognised; another isn't.
	host := strings.TrimPrefix(app.URL, "http://")
	c := want(do(ann, "POST", "/api/v2/settings/domain/check", `{"domain":"`+host+`","https":false}`), 200)["check"].(map[string]any)
	if c["reachable"] != true || c["ok"] != true || c["pointsHere"] != false {
		t.Fatalf("check self = %v", c)
	}
	c = want(do(ann, "POST", "/api/v2/settings/domain/check", `{"domain":"`+strings.TrimPrefix(gh.URL, "http://")+`","https":false}`), 200)["check"].(map[string]any)
	if c["reachable"] != false || !strings.Contains(c["message"].(string), "not to this server") || !strings.Contains(c["reachError"].(string), "something other than this server") {
		t.Fatalf("check other = %v", c)
	}
	want(do("", "GET", "/api/v2/health/probe/nope", ""), 404)

	// Removing the domain deletes the route and goes back to PUBLIC_URL.
	d = want(do(ann, "DELETE", "/api/v2/settings/domain", ""), 200)["domain"].(map[string]any)
	if _, err := os.Stat(filepath.Join(traefik, "config.yml")); !os.IsNotExist(err) || d["effectiveUrl"] != "http://env.test" {
		t.Fatalf("after delete: %v, %v", err, d)
	}
	// A route someone else wrote is left alone.
	_ = os.WriteFile(filepath.Join(traefik, "config.yml"), []byte("http: {}\n"), 0o644)
	want(do(ann, "DELETE", "/api/v2/settings/domain", ""), 200)
	if _, err := os.Stat(filepath.Join(traefik, "config.yml")); err != nil {
		t.Fatal("deleted a file it didn't write")
	}

	// Audit logs.
	var annID, benID string
	_ = pool.QueryRow(ctx, `SELECT "id" FROM "User" WHERE "email" = 'ann@example.com'`).Scan(&annID)
	_ = pool.QueryRow(ctx, `SELECT "id" FROM "User" WHERE "email" = 'ben@example.com'`).Scan(&benID)
	var cyID string
	_ = pool.QueryRow(ctx, `SELECT "id" FROM "User" WHERE "email" = 'cy@example.com'`).Scan(&cyID)
	_, _ = pool.Exec(ctx, `INSERT INTO "Team" ("id", "name", "ownerId", "updatedAt") VALUES ('t', 'T', $1, now())`, cyID)
	_, _ = pool.Exec(ctx, `INSERT INTO "TeamMember" ("id", "userId", "teamId", "role") VALUES ('m1', $1, 't', 'OWNER'), ('m2', $2, 't', 'MEMBER')`, cyID, benID)
	lg.Log(ctx, audit.Entry{UserID: benID, Action: "FILE_UPLOAD", TeamID: "t", ResourceType: "file", IP: "198.51.100.7"})
	lg.Log(ctx, audit.Entry{UserID: cyID, Action: "FILE_DELETE", TeamID: "t", ResourceType: "file"})
	logs := func(cred, q string, code int) []any {
		t.Helper()
		b := want(do(cred, "GET", "/api/v2/audit-logs"+q, ""), code)
		l, _ := b["logs"].([]any)
		return l
	}
	for _, e := range logs(ben, "", 200) {
		if e.(map[string]any)["user"].(map[string]any)["id"] != benID {
			t.Fatal("ben sees someone else's entry")
		}
	}
	if l := logs(ben, "?teamId=t", 200); len(l) != 1 {
		t.Fatalf("member sees %d team entries", len(l))
	}
	if l := logs(cy, "?teamId=t", 200); len(l) != 2 {
		t.Fatalf("team owner sees %d team entries", len(l))
	}
	l := logs(cy, "?teamId=t&action=file_upload", 200)
	if len(l) != 1 || l[0].(map[string]any)["ipAddress"] != nil {
		t.Fatalf("team owner sees %v (and no IP of others)", l)
	}
	logs(ben, "?all=1", 403)
	if l := logs(ann, "?all=1&userId="+benID, 200); len(l) < 2 || l[0].(map[string]any)["ipAddress"] == nil {
		t.Fatalf("admin sees %v", l)
	}
	logs(ann, "?from=yesterday", 400)
	if l := logs(ann, "?all=1&to=2000-01-01", 200); len(l) != 0 {
		t.Fatalf("date filter = %d", len(l))
	}
	if b := want(do(key, "GET", "/api/v2/audit-logs?limit=1", ""), 200); b["nextOffset"] != float64(1) {
		t.Fatalf("paging = %v", b)
	}

	// Backup: admin session only, keyword rules.
	want(do(ann, "POST", "/api/v2/admin/backup/export", `{"keyword":"short"}`), 400)
	want(do(ann, "POST", "/api/v2/admin/backup/export", `{"keyword":"has a space in it"}`), 400)
	want(do(ben, "POST", "/api/v2/admin/backup/export", `{"keyword":"long-enough-keyword"}`), 403)
	want(do(key, "POST", "/api/v2/admin/backup/export", `{"keyword":"long-enough-keyword"}`), 403)
	ex := want(do(ann, "POST", "/api/v2/admin/backup/export", `{"keyword":"long-enough-keyword"}`), 200)
	if ex["counts"].(map[string]any)["users"] != float64(3) {
		t.Fatalf("export = %v", ex["counts"])
	}
	body, _ := json.Marshal(map[string]string{"keyword": "wrong-keyword", "backup": ex["backup"].(string)})
	if b := want(do(ann, "POST", "/api/v2/admin/backup/import", string(body)), 400); b["code"] != "invalid_backup" {
		t.Fatalf("wrong keyword = %v", b)
	}
	body, _ = json.Marshal(map[string]string{"keyword": "long-enough-keyword", "backup": ex["backup"].(string)})
	if b := want(do(ann, "POST", "/api/v2/admin/backup/import", string(body)), 200)["imported"].(map[string]any); b["counts"].(map[string]any)["users"] != float64(3) {
		t.Fatalf("import = %v", b)
	}
	var n int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM "AuditLog" WHERE "action" IN ('BACKUP_EXPORT', 'BACKUP_IMPORT')`).Scan(&n)
	if n != 2 {
		t.Fatalf("backup audit rows = %d", n)
	}
}
