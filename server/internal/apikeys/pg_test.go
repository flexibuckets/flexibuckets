package apikeys_test

// API key tests against real Postgres, through the real auth middleware.
// They run only when FB_TEST_DATABASE_URL is set, and they wipe the public
// schema.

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
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/flexibuckets/flexibuckets/server/internal/apikeys"
	"github.com/flexibuckets/flexibuckets/server/internal/audit"
	"github.com/flexibuckets/flexibuckets/server/internal/auth"
	"github.com/flexibuckets/flexibuckets/server/internal/crypto"
	"github.com/flexibuckets/flexibuckets/server/internal/db"
	"github.com/flexibuckets/flexibuckets/server/internal/server"
	"github.com/flexibuckets/flexibuckets/server/internal/teams"
)

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

type env struct {
	t      *testing.T
	ctx    context.Context
	pool   *pgxpool.Pool
	h      http.Handler
	cookie string // ann's session
	other  string // ben's session
}

func setup(t *testing.T) *env {
	t.Helper()
	url := os.Getenv("FB_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("FB_TEST_DATABASE_URL not set; skipping Postgres test")
	}
	ctx := context.Background()
	pool, err := db.Open(ctx, url)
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
	if _, err := pool.Exec(ctx, `INSERT INTO "settings" ("id", "allowSignups", "updatedAt") VALUES ('s', true, now())`); err != nil {
		t.Fatal(err)
	}
	authSvc := auth.NewService(auth.NewPGStore(pool), auth.Options{Logger: quiet})
	session := func(email string) string {
		if _, err := authSvc.Register(ctx, email, "correct horse battery", "", auth.ClientMeta{}); err != nil {
			t.Fatal(err)
		}
		_, tok, err := authSvc.Login(ctx, email, "correct horse battery", auth.ClientMeta{})
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	lg := audit.NewPG(pool, quiet)
	h := server.New(server.Deps{
		Auth:    auth.NewHandler(authSvc, auth.HTTPOptions{Logger: quiet}),
		Teams:   teams.NewHandler(teams.NewService(pool, teams.Options{Audit: lg, Logger: quiet}), teams.HTTPOptions{Logger: quiet}),
		APIKeys: apikeys.NewHandler(apikeys.NewService(pool, apikeys.Options{Audit: lg, Logger: quiet}), apikeys.HTTPOptions{Logger: quiet}),
		Logger:  quiet,
	})
	return &env{t: t, ctx: ctx, pool: pool, h: h, cookie: session("ann@example.com"), other: session("ben@example.com")}
}

// do sends a request with a session cookie ("" for none) or an API key
// (when cred starts with "flex_").
func (e *env) do(cred, method, path string, body any) *httptest.ResponseRecorder {
	e.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	r := httptest.NewRequest(method, "http://fb.test"+path, rd)
	r.Header.Set("Content-Type", "application/json")
	switch {
	case strings.HasPrefix(cred, "flex_"):
		r.Header.Set("Authorization", "Bearer "+cred)
	case cred != "":
		r.AddCookie(&http.Cookie{Name: auth.CookieName, Value: cred})
		r.Header.Set("Origin", "http://fb.test")
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

func (e *env) json(cred, method, path string, body any, want int) map[string]any {
	e.t.Helper()
	w := e.do(cred, method, path, body)
	if w.Code != want {
		e.t.Fatalf("%s %s = %d, want %d: %s", method, path, w.Code, want, w.Body)
	}
	out := map[string]any{}
	if w.Body.Len() > 0 {
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			e.t.Fatalf("%s %s: %v: %s", method, path, err, w.Body)
		}
	}
	return out
}

func TestAPIKeyLifecycle(t *testing.T) {
	e := setup(t)

	k := e.json(e.cookie, "POST", "/api/v2/api-keys", map[string]any{"name": "  backup script "}, 201)["apiKey"].(map[string]any)
	secret := k["key"].(string)
	if len(secret) != 37 || !strings.HasPrefix(secret, "flex_") || k["name"] != "backup script" ||
		k["hint"] != "flex_…"+secret[33:] || k["readOnly"] != false || k["expiresAt"] != nil {
		t.Fatalf("created = %v", k)
	}
	// Only the hash is stored.
	var stored string
	if err := e.pool.QueryRow(e.ctx, `SELECT "hashedKey" FROM "ApiKey" WHERE "id" = $1`, k["id"]).Scan(&stored); err != nil ||
		stored != crypto.HashAPIKey(secret) {
		t.Fatalf("stored = %q, %v", stored, err)
	}

	// The key works, and is listed without its secret, with lastUsedAt.
	e.json(secret, "GET", "/api/v2/auth/me", nil, 200)
	list := e.json(e.cookie, "GET", "/api/v2/api-keys", nil, 200)["apiKeys"].([]any)
	if len(list) != 1 || list[0].(map[string]any)["lastUsedAt"] == nil || list[0].(map[string]any)["key"] != nil {
		t.Fatalf("list = %v", list)
	}

	// A key can't manage keys, even its own.
	for _, c := range []struct{ m, p string }{{"GET", "/api/v2/api-keys"}, {"POST", "/api/v2/api-keys"},
		{"POST", "/api/v2/api-keys/" + k["id"].(string) + "/regenerate"}, {"DELETE", "/api/v2/api-keys/" + k["id"].(string)}} {
		if w := e.do(secret, c.m, c.p, map[string]any{"name": "x"}); w.Code != 403 || !strings.Contains(w.Body.String(), "session_required") {
			t.Fatalf("key %s %s = %d %s", c.m, c.p, w.Code, w.Body)
		}
	}
	e.json("", "GET", "/api/v2/api-keys", nil, 401)

	// Someone else's key is invisible.
	if len(e.json(e.other, "GET", "/api/v2/api-keys", nil, 200)["apiKeys"].([]any)) != 0 {
		t.Fatal("ben sees ann's key")
	}
	e.json(e.other, "DELETE", "/api/v2/api-keys/"+k["id"].(string), nil, 404)
	e.json(e.other, "POST", "/api/v2/api-keys/"+k["id"].(string)+"/regenerate", nil, 404)

	// Rename, set and clear an expiry; access can't change.
	soon := time.Now().Add(time.Hour).UTC().Truncate(time.Millisecond)
	u := e.json(e.cookie, "PATCH", "/api/v2/api-keys/"+k["id"].(string), map[string]any{"name": "nightly", "expiresAt": soon}, 200)["apiKey"].(map[string]any)
	if u["name"] != "nightly" || u["expiresAt"] != soon.Format("2006-01-02T15:04:05.999Z07:00") {
		t.Fatalf("updated = %v", u)
	}
	if u = e.json(e.cookie, "PATCH", "/api/v2/api-keys/"+k["id"].(string), map[string]any{"expiresAt": nil}, 200)["apiKey"].(map[string]any); u["expiresAt"] != nil || u["name"] != "nightly" {
		t.Fatalf("cleared = %v", u)
	}
	e.json(e.cookie, "PATCH", "/api/v2/api-keys/"+k["id"].(string), map[string]any{"readOnly": true}, 400)
	e.json(e.cookie, "PATCH", "/api/v2/api-keys/"+k["id"].(string), map[string]any{"expiresAt": time.Now().Add(-time.Hour)}, 400)
	e.json(e.cookie, "POST", "/api/v2/api-keys", map[string]any{"name": " "}, 400)

	// Regenerating: the old secret dies at once, the new one works.
	r := e.json(e.cookie, "POST", "/api/v2/api-keys/"+k["id"].(string)+"/regenerate", nil, 200)["apiKey"].(map[string]any)
	fresh := r["key"].(string)
	if fresh == secret || r["id"] != k["id"] || r["lastUsedAt"] != nil {
		t.Fatalf("regenerated = %v", r)
	}
	e.json(secret, "GET", "/api/v2/auth/me", nil, 401)
	e.json(fresh, "GET", "/api/v2/auth/me", nil, 200)

	// Revoking.
	e.json(e.cookie, "DELETE", "/api/v2/api-keys/"+k["id"].(string), nil, 204)
	e.json(fresh, "GET", "/api/v2/auth/me", nil, 401)

	var actions string
	if err := e.pool.QueryRow(e.ctx, `SELECT string_agg("action"::text, ',' ORDER BY "createdAt", "action")
		FROM "AuditLog" WHERE "resourceType" = 'apiKey'`).Scan(&actions); err != nil {
		t.Fatal(err)
	}
	for _, a := range []string{"API_KEY_CREATE", "API_KEY_UPDATE", "API_KEY_REGENERATE", "API_KEY_DELETE"} {
		if !strings.Contains(actions, a) {
			t.Fatalf("audit = %s, missing %s", actions, a)
		}
	}
}

func TestReadOnlyAndExpiredKeys(t *testing.T) {
	e := setup(t)
	ro := e.json(e.cookie, "POST", "/api/v2/api-keys", map[string]any{"name": "dashboard", "readOnly": true}, 201)["apiKey"].(map[string]any)
	secret := ro["key"].(string)
	e.json(secret, "GET", "/api/v2/teams", nil, 200)
	if out := e.json(secret, "POST", "/api/v2/teams", map[string]any{"name": "nope"}, 403); out["code"] != "read_only_key" {
		t.Fatalf("read-only write = %v", out)
	}
	rw := e.json(e.cookie, "POST", "/api/v2/api-keys", map[string]any{"name": "writer"}, 201)["apiKey"].(map[string]any)
	e.json(rw["key"].(string), "POST", "/api/v2/teams", map[string]any{"name": "yes"}, 201)

	// Expired keys stop working and are flagged in the list.
	if _, err := e.pool.Exec(e.ctx, `UPDATE "ApiKey" SET "expiresAt" = (now() AT TIME ZONE 'UTC') - interval '1 second' WHERE "id" = $1`, ro["id"]); err != nil {
		t.Fatal(err)
	}
	e.json(secret, "GET", "/api/v2/teams", nil, 401)
	for _, k := range e.json(e.cookie, "GET", "/api/v2/api-keys", nil, 200)["apiKeys"].([]any) {
		m := k.(map[string]any)
		if (m["id"] == ro["id"]) != (m["expired"] == true) {
			t.Fatalf("expired flag = %v", m)
		}
	}

	// v1 keys (no hint, no flags) still work and are listed.
	if _, err := e.pool.Exec(e.ctx, `INSERT INTO "ApiKey" ("id", "name", "hashedKey", "userId")
		SELECT 'v1key', 'old', $1, "id" FROM "User" WHERE "email" = 'ann@example.com'`, crypto.HashAPIKey("flex_madeByVersionOne0000000000000000")); err != nil {
		t.Fatal(err)
	}
	e.json("flex_madeByVersionOne0000000000000000", "POST", "/api/v2/teams", map[string]any{"name": "v1"}, 201)
	if n := len(e.json(e.cookie, "GET", "/api/v2/api-keys", nil, 200)["apiKeys"].([]any)); n != 3 {
		t.Fatalf("listed %d keys", n)
	}
}

func TestKeyCap(t *testing.T) {
	e := setup(t)
	for i := range apikeys.MaxKeysPerUser {
		e.json(e.cookie, "POST", "/api/v2/api-keys", map[string]any{"name": "k" + string(rune('A'+i%26))}, 201)
	}
	if out := e.json(e.cookie, "POST", "/api/v2/api-keys", map[string]any{"name": "one too many"}, 409); out["code"] != "too_many" {
		t.Fatalf("cap = %v", out)
	}
}
