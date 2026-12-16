package auth_test

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/flexibuckets/flexibuckets/server/internal/auth"
	"github.com/flexibuckets/flexibuckets/server/internal/crypto"
	"github.com/flexibuckets/flexibuckets/server/internal/server"
)

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time      { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) Add(d time.Duration) { c.mu.Lock(); c.t = c.t.Add(d); c.mu.Unlock() }
func newClock() *clock               { return &clock{t: time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)} }

type env struct {
	t     *testing.T
	store *fakeStore
	clock *clock
	h     http.Handler
}

func newEnv(t *testing.T) *env {
	t.Helper()
	store, clk := newFakeStore(), newClock()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	svc := auth.NewService(store, auth.Options{Now: clk.Now, Logger: log, SessionTTL: 24 * time.Hour, LoginAttempts: 5})
	h := server.New(server.Deps{Auth: auth.NewHandler(svc, auth.HTTPOptions{Logger: log}), Logger: log, Version: "test"})
	return &env{t: t, store: store, clock: clk, h: h}
}

type req struct {
	method, path, body string
	cookie             *http.Cookie
	headers            map[string]string
}

func (e *env) do(r req) *httptest.ResponseRecorder {
	e.t.Helper()
	hr := httptest.NewRequest(r.method, "http://files.test"+r.path, strings.NewReader(r.body))
	hr.RemoteAddr = "203.0.113.7:4444"
	if r.body != "" {
		hr.Header.Set("Content-Type", "application/json")
	}
	if r.method != http.MethodGet {
		hr.Header.Set("Origin", "http://files.test")
	}
	for k, v := range r.headers {
		if v == "" {
			hr.Header.Del(k)
		} else {
			hr.Header.Set(k, v)
		}
	}
	if r.cookie != nil {
		hr.AddCookie(r.cookie)
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, hr)
	return rec
}

func sessionCookie(t *testing.T, rec *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.CookieName && c.Value != "" {
			return c
		}
	}
	t.Fatalf("no session cookie in response (status %d, body %s)", rec.Code, rec.Body)
	return nil
}

func decodeUser(t *testing.T, rec *httptest.ResponseRecorder) auth.User {
	t.Helper()
	var out struct{ User auth.User }
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out.User
}

func wantStatus(t *testing.T, rec *httptest.ResponseRecorder, code int) {
	t.Helper()
	if rec.Code != code {
		t.Fatalf("status = %d, want %d; body: %s", rec.Code, code, rec.Body)
	}
}

const signup = `{"email":"Owner@Example.com","password":"s3cret-pass","name":"Owner"}`

func TestFirstUserBecomesAdminAndIsSignedIn(t *testing.T) {
	e := newEnv(t)
	rec := e.do(req{method: "GET", path: "/api/v2/auth/setup"})
	wantStatus(t, rec, 200)
	if !strings.Contains(rec.Body.String(), `"needsSetup":true`) {
		t.Fatalf("setup = %s", rec.Body)
	}

	rec = e.do(req{method: "POST", path: "/api/v2/auth/register", body: signup})
	wantStatus(t, rec, 201)
	u := decodeUser(t, rec)
	if !u.IsAdmin || u.Email != "owner@example.com" {
		t.Fatalf("user = %+v, want admin with lower-cased email", u)
	}
	if strings.Contains(rec.Body.String(), "password") {
		t.Fatal("response leaks password hash")
	}
	c := sessionCookie(t, rec)
	if !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Secure {
		t.Fatalf("cookie flags = %+v (plain-HTTP request should not be Secure)", c)
	}

	rec = e.do(req{method: "GET", path: "/api/v2/auth/me", cookie: c})
	wantStatus(t, rec, 200)
	if decodeUser(t, rec).ID != u.ID {
		t.Fatal("me returned another user")
	}
	if got := e.store.audits; len(got) != 2 || got[0].action != "USER_SIGNUP" || got[1].action != "USER_SIGNIN" || got[0].ip != "203.0.113.7" {
		t.Fatalf("audits = %+v", got)
	}
}

func TestSignupPolicy(t *testing.T) {
	e := newEnv(t)
	wantStatus(t, e.do(req{method: "POST", path: "/api/v2/auth/register", body: signup}), 201)

	second := `{"email":"two@example.com","password":"another-pass"}`
	wantStatus(t, e.do(req{method: "POST", path: "/api/v2/auth/register", body: second}), 403)

	e.store.signupsAllowed = true
	rec := e.do(req{method: "POST", path: "/api/v2/auth/register", body: second})
	wantStatus(t, rec, 201)
	if decodeUser(t, rec).IsAdmin {
		t.Fatal("second user must not be admin")
	}
	wantStatus(t, e.do(req{method: "POST", path: "/api/v2/auth/register", body: `{"email":"TWO@example.com","password":"another-pass"}`}), 409)
}

func TestRegisterValidation(t *testing.T) {
	e := newEnv(t)
	for _, body := range []string{
		`{"email":"not-an-email","password":"long-enough"}`,
		`{"email":"a@b.co","password":"short"}`,
		`{"email":"a@b.co","password":"` + strings.Repeat("x", 73) + `"}`,
		`{"email":"a@b.co","password":"long-enough","extra":1}`,
		`not json`,
	} {
		wantStatus(t, e.do(req{method: "POST", path: "/api/v2/auth/register", body: body}), 400)
	}
	wantStatus(t, e.do(req{method: "POST", path: "/api/v2/auth/register", body: signup,
		headers: map[string]string{"Content-Type": "text/plain"}}), 415)
}

func TestLoginLogout(t *testing.T) {
	e := newEnv(t)
	wantStatus(t, e.do(req{method: "POST", path: "/api/v2/auth/register", body: signup}), 201)

	wantStatus(t, e.do(req{method: "POST", path: "/api/v2/auth/login", body: `{"email":"owner@example.com","password":"wrong-pass"}`}), 401)
	wantStatus(t, e.do(req{method: "POST", path: "/api/v2/auth/login", body: `{"email":"nobody@example.com","password":"wrong-pass"}`}), 401)

	rec := e.do(req{method: "POST", path: "/api/v2/auth/login", body: `{"email":"OWNER@example.com","password":"s3cret-pass"}`})
	wantStatus(t, rec, 200)
	c := sessionCookie(t, rec)

	wantStatus(t, e.do(req{method: "POST", path: "/api/v2/auth/logout", cookie: c}), 204)
	wantStatus(t, e.do(req{method: "GET", path: "/api/v2/auth/me", cookie: c}), 401)
}

func TestV1PasswordHashLogsIn(t *testing.T) {
	b, err := os.ReadFile("../crypto/testdata/v1-fixtures.json")
	if err != nil {
		t.Fatal(err)
	}
	var fx struct {
		Bcrypt []struct{ Password, Hash string }
	}
	if err := json.Unmarshal(b, &fx); err != nil {
		t.Fatal(err)
	}
	e := newEnv(t)
	// v1 stored emails exactly as typed.
	e.store.users["v1user"] = auth.User{ID: "v1user", Email: "Legacy@Example.com", PasswordHash: fx.Bcrypt[0].Hash}
	body, _ := json.Marshal(map[string]string{"email": "Legacy@Example.com", "password": fx.Bcrypt[0].Password})
	wantStatus(t, e.do(req{method: "POST", path: "/api/v2/auth/login", body: string(body)}), 200)
}

func TestSessionExpiryAndSliding(t *testing.T) {
	e := newEnv(t)
	c := sessionCookie(t, e.do(req{method: "POST", path: "/api/v2/auth/register", body: signup}))

	// Used every 20h, a 24h session keeps sliding forward.
	for i := 0; i < 3; i++ {
		e.clock.Add(20 * time.Hour)
		wantStatus(t, e.do(req{method: "GET", path: "/api/v2/auth/me", cookie: c}), 200)
	}
	e.clock.Add(25 * time.Hour)
	rec := e.do(req{method: "GET", path: "/api/v2/auth/me", cookie: c})
	wantStatus(t, rec, 401)
	for _, ck := range rec.Result().Cookies() {
		if ck.Name == auth.CookieName && ck.MaxAge < 0 {
			return // stale cookie cleared
		}
	}
	t.Fatal("expired session cookie was not cleared")
}

func TestCSRFOriginCheck(t *testing.T) {
	e := newEnv(t)
	c := sessionCookie(t, e.do(req{method: "POST", path: "/api/v2/auth/register", body: signup}))

	evil := map[string]string{"Origin": "https://evil.example"}
	wantStatus(t, e.do(req{method: "POST", path: "/api/v2/auth/logout", cookie: c, headers: evil}), 403)
	wantStatus(t, e.do(req{method: "POST", path: "/api/v2/auth/login", body: signup, headers: evil}), 403)
	// Cookie-authenticated POST with no Origin or Referer is refused.
	wantStatus(t, e.do(req{method: "POST", path: "/api/v2/auth/logout", cookie: c, headers: map[string]string{"Origin": ""}}), 403)
	// Same-site Referer is accepted in place of Origin.
	wantStatus(t, e.do(req{method: "POST", path: "/api/v2/auth/logout", cookie: c,
		headers: map[string]string{"Origin": "", "Referer": "http://files.test/app/settings"}}), 204)
	if e.store.sessionCount() != 0 {
		t.Fatal("session should be gone after logout")
	}
}

func TestAPIKeyBearer(t *testing.T) {
	e := newEnv(t)
	u := decodeUser(t, e.do(req{method: "POST", path: "/api/v2/auth/register", body: signup}))
	key := "flex_" + strings.Repeat("k", 32)
	e.store.apiKeys[crypto.HashAPIKey(key)] = u.ID

	rec := e.do(req{method: "GET", path: "/api/v2/auth/me", headers: map[string]string{"Authorization": "Bearer " + key}})
	wantStatus(t, rec, 200)
	if !strings.Contains(rec.Body.String(), `"authMethod":"api_key"`) {
		t.Fatalf("body = %s", rec.Body)
	}
	wantStatus(t, e.do(req{method: "GET", path: "/api/v2/auth/me", headers: map[string]string{"Authorization": "Bearer flex_wrong"}}), 401)
	wantStatus(t, e.do(req{method: "GET", path: "/api/v2/auth/me", headers: map[string]string{"Authorization": "Basic abc"}}), 401)
}

func TestLoginRateLimit(t *testing.T) {
	e := newEnv(t)
	wantStatus(t, e.do(req{method: "POST", path: "/api/v2/auth/register", body: signup}), 201)
	bad := `{"email":"owner@example.com","password":"wrong-pass"}`
	for i := 0; i < 5; i++ {
		wantStatus(t, e.do(req{method: "POST", path: "/api/v2/auth/login", body: bad}), 401)
	}
	rec := e.do(req{method: "POST", path: "/api/v2/auth/login", body: `{"email":"owner@example.com","password":"s3cret-pass"}`})
	wantStatus(t, rec, 429)
	if rec.Header().Get("Retry-After") == "" {
		t.Fatal("missing Retry-After")
	}
	e.clock.Add(16 * time.Minute)
	wantStatus(t, e.do(req{method: "POST", path: "/api/v2/auth/login", body: `{"email":"owner@example.com","password":"s3cret-pass"}`}), 200)
}

func TestSecureCookieBehindHTTPSProxy(t *testing.T) {
	e := newEnv(t)
	rec := e.do(req{method: "POST", path: "/api/v2/auth/register", body: signup,
		headers: map[string]string{"X-Forwarded-Proto": "https"}})
	if !sessionCookie(t, rec).Secure {
		t.Fatal("cookie should be Secure when the proxy says https")
	}
}

func TestClientIP(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "10.0.0.2:1234"
	r.Header.Set("X-Forwarded-For", "1.1.1.1, 198.51.100.9")
	if got := auth.ClientIP(r, false); got != "10.0.0.2" {
		t.Errorf("untrusted proxy: got %s", got)
	}
	if got := auth.ClientIP(r, true); got != "198.51.100.9" {
		t.Errorf("trusted proxy: got %s", got)
	}
}

func TestUnknownAPIRouteIs404JSON(t *testing.T) {
	e := newEnv(t)
	rec := e.do(req{method: "GET", path: "/api/v2/nope"})
	wantStatus(t, rec, 404)
	if !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") {
		t.Fatal("want JSON 404")
	}
}
