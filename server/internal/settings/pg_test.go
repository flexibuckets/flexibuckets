package settings_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/flexibuckets/flexibuckets/server/internal/audit"
	"github.com/flexibuckets/flexibuckets/server/internal/auth"
	"github.com/flexibuckets/flexibuckets/server/internal/crypto"
	"github.com/flexibuckets/flexibuckets/server/internal/db"
	"github.com/flexibuckets/flexibuckets/server/internal/server"
	"github.com/flexibuckets/flexibuckets/server/internal/settings"
	"github.com/flexibuckets/flexibuckets/server/internal/stats"
)

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

func TestSettingsStatsAndProfileHTTP(t *testing.T) {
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
	authSvc := auth.NewService(auth.NewPGStore(pool), auth.Options{Logger: quiet})
	lg := audit.NewPG(pool, quiet)
	h := server.New(server.Deps{
		Auth: auth.NewHandler(authSvc, auth.HTTPOptions{Logger: quiet}),
		Settings: settings.NewHandler(pool, settings.Options{Server: settings.Server{Version: "test", PublicURL: "https://files.test",
			TrashRetentionHours: 720}, EmailConfigured: func(context.Context) bool { return false }, Audit: lg, Logger: quiet}),
		Stats:  stats.NewHandler(stats.NewService(pool, "test", nil), quiet),
		Logger: quiet,
	})
	signIn := func(email string) string {
		_, tok, err := authSvc.Login(ctx, email, "correct horse battery", auth.ClientMeta{})
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	if _, err := authSvc.Register(ctx, "admin@example.com", "correct horse battery", "", auth.ClientMeta{}); err != nil {
		t.Fatal(err)
	}
	admin := signIn("admin@example.com")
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

	s := want(do(admin, "GET", "/api/v2/settings", ""), 200)["settings"].(map[string]any)
	if s["allowSignups"] != false || s["emailConfigured"] != false || s["server"].(map[string]any)["trashRetentionHours"] != float64(720) {
		t.Fatalf("settings = %v", s)
	}
	// Opening signups lets a second person register.
	want(do(admin, "PATCH", "/api/v2/settings", `{"allowSignups":true}`), 200)
	if _, err := authSvc.Register(ctx, "ben@example.com", "correct horse battery", "", auth.ClientMeta{}); err != nil {
		t.Fatalf("signup after opening: %v", err)
	}
	ben := signIn("ben@example.com")
	want(do(admin, "PATCH", "/api/v2/settings", `{"allowSignups":false}`), 200)
	if _, err := authSvc.Register(ctx, "cy@example.com", "correct horse battery", "", auth.ClientMeta{}); err == nil {
		t.Fatal("signup after closing")
	}

	// Non-admins and API keys can't touch settings; admin stats need admin.
	want(do(ben, "GET", "/api/v2/settings", ""), 403)
	want(do(ben, "PATCH", "/api/v2/settings", `{"allowSignups":true}`), 403)
	var adminID string
	_ = pool.QueryRow(ctx, `SELECT "id" FROM "User" WHERE "email" = 'admin@example.com'`).Scan(&adminID)
	key := "flex_settingsTestKey0000000000000000"
	if _, err := pool.Exec(ctx, `INSERT INTO "ApiKey" ("id", "name", "hashedKey", "userId", "readOnly") VALUES ('k', 'k', $1, $2, true)`,
		crypto.HashAPIKey(key), adminID); err != nil {
		t.Fatal(err)
	}
	want(do(key, "GET", "/api/v2/settings", ""), 403)
	// Stats only read, so a (read-only) key may call them.
	if st := want(do(key, "GET", "/api/v2/admin/stats", ""), 200)["stats"].(map[string]any); st["users"] != float64(2) {
		t.Fatalf("admin stats = %v", st)
	}
	want(do(ben, "GET", "/api/v2/admin/stats", ""), 403)
	if st := want(do(ben, "GET", "/api/v2/stats", ""), 200)["stats"].(map[string]any); st["files"] != float64(0) {
		t.Fatalf("ben stats = %v", st)
	}
	want(do("", "GET", "/api/v2/stats", ""), 401)

	// Profile: name changes, too long is refused, keys can't.
	if u := want(do(ben, "PATCH", "/api/v2/auth/me", `{"name":"  Ben B "}`), 200)["user"].(map[string]any); u["name"] != "Ben B" {
		t.Fatalf("profile = %v", u)
	}
	want(do(ben, "PATCH", "/api/v2/auth/me", `{"name":"`+strings.Repeat("x", 101)+`"}`), 400)
	want(do(key, "PATCH", "/api/v2/auth/me", `{"name":"x"}`), 403)

	var n int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM "AuditLog" WHERE "action" IN ('SETTINGS_UPDATE', 'USER_SETTINGS_UPDATE')`).Scan(&n)
	if n != 3 {
		t.Fatalf("audit rows = %d", n)
	}
}
