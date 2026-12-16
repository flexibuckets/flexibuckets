package server_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/flexibuckets/flexibuckets/server/internal/auth"
	"github.com/flexibuckets/flexibuckets/server/internal/server"
	"github.com/flexibuckets/flexibuckets/server/web"
	"testing/fstest"
)

func TestAPINotSwallowed(t *testing.T) {
	// Requests without a cookie or key never reach the store, so none is needed.
	authHTTP := auth.NewHandler(auth.NewService(nil, auth.Options{Logger: quiet}), auth.HTTPOptions{Logger: quiet})
	stub := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "UI") })
	h := server.New(server.Deps{Auth: authHTTP, UI: stub, Logger: quiet})
	get := func(p string) (*http.Response, string) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", p, nil))
		b, _ := io.ReadAll(rec.Result().Body)
		return rec.Result(), string(b)
	}
	for _, p := range []string{"/api/v2/nope", "/api/whatever"} {
		res, body := get(p)
		if res.StatusCode != 404 || !strings.Contains(res.Header.Get("Content-Type"), "json") || strings.TrimSpace(body) != `{"error":"Not found"}` {
			t.Errorf("GET %s = %d %q", p, res.StatusCode, body)
		}
	}
	for _, p := range []string{"/b/x", "/"} {
		if res, body := get(p); res.StatusCode != 200 || body != "UI" {
			t.Errorf("GET %s = %d %q", p, res.StatusCode, body)
		}
	}
}

func TestUIReferrerPolicyWins(t *testing.T) {
	authHTTP := auth.NewHandler(auth.NewService(nil, auth.Options{Logger: quiet}), auth.HTTPOptions{Logger: quiet})
	ui := web.HandlerFS(fstest.MapFS{"index.html": {Data: []byte("app")}})
	h := server.New(server.Deps{Auth: authHTTP, UI: ui, Logger: quiet})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/b/x", nil))
	if got := rec.Header().Get("Referrer-Policy"); got != "same-origin" {
		t.Errorf("UI Referrer-Policy = %q", got)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/v2/nope", nil))
	if got := rec.Header().Get("Referrer-Policy"); got != "strict-origin-when-cross-origin" {
		t.Errorf("API Referrer-Policy = %q", got)
	}
}

// failingStore fails every session lookup, like a Postgres outage.
type failingStore struct{ auth.Store }

func (failingStore) SessionByID(context.Context, string, time.Time) (auth.Session, error) {
	return auth.Session{}, errors.New("db down")
}

func TestUIServedWithoutAuth(t *testing.T) {
	authHTTP := auth.NewHandler(auth.NewService(failingStore{}, auth.Options{Logger: quiet}), auth.HTTPOptions{Logger: quiet})
	ui := web.HandlerFS(fstest.MapFS{"index.html": {Data: []byte("app")}})
	h := server.New(server.Deps{Auth: authHTTP, UI: ui, Logger: quiet})
	do := func(p string, hdr map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", p, nil)
		req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: "tok"})
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	if rec := do("/", nil); rec.Code != 200 || rec.Body.String() != "app" {
		t.Errorf("GET / with failing store = %d %q", rec.Code, rec.Body.String())
	}
	if rec := do("/", map[string]string{"Authorization": "Basic x"}); rec.Code != 200 || rec.Body.String() != "app" {
		t.Errorf("GET / with Basic auth = %d %q", rec.Code, rec.Body.String())
	}
	// API paths still authenticate, including via unclean paths.
	for _, p := range []string{"/api/v2/me", "/api/v2/nope", "/x/../api/v2/me"} {
		if rec := do(p, nil); rec.Code == 200 || strings.Contains(rec.Body.String(), "app") {
			t.Errorf("GET %s with failing store = %d %q, want not the UI", p, rec.Code, rec.Body.String())
		}
	}
	if rec := do("/api/v2/me", map[string]string{"Authorization": "Basic x"}); rec.Code != 401 {
		t.Errorf("API with Basic auth = %d, want 401", rec.Code)
	}
	if rec := do("/api/v2/me", nil); rec.Code != 500 {
		t.Errorf("API with failing store = %d, want 500", rec.Code)
	}
}
