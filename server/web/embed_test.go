package web

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func testFS() fstest.MapFS {
	return fstest.MapFS{
		"index.html":           {Data: []byte("<html>app</html>")},
		"assets/app-abc123.js": {Data: []byte("console.log(1)")},
		"favicon.svg":          {Data: []byte("<svg/>")},
	}
}

func do(h http.Handler, method, target string) (*http.Response, string) {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, target, nil))
	res := rec.Result()
	b, _ := io.ReadAll(res.Body)
	return res, string(b)
}

func TestSPAFallback(t *testing.T) {
	h := HandlerFS(testFS())
	for _, p := range []string{"/", "/b/x?folder=y", "/reset-password", "/shared", "/shared/"} {
		res, body := do(h, "GET", p)
		if res.StatusCode != 200 || body != "<html>app</html>" {
			t.Errorf("GET %s = %d %q", p, res.StatusCode, body)
		}
		if got := res.Header.Get("Cache-Control"); got != "no-cache" {
			t.Errorf("GET %s Cache-Control = %q", p, got)
		}
		if got := res.Header.Get("Content-Security-Policy"); got != cspValue {
			t.Errorf("GET %s CSP = %q", p, got)
		}
		for _, part := range []string{"frame-src 'self' https: http:", "frame-ancestors 'none'"} {
			if !strings.Contains(res.Header.Get("Content-Security-Policy"), part) {
				t.Errorf("GET %s CSP lacks %q", p, part)
			}
		}
		if got := res.Header.Get("Referrer-Policy"); got != "same-origin" {
			t.Errorf("GET %s Referrer-Policy = %q", p, got)
		}
	}
	res, _ := do(h, "GET", "/assets/app-abc123.js")
	if res.StatusCode != 200 || res.Header.Get("Cache-Control") != "public, max-age=31536000, immutable" ||
		!strings.HasPrefix(res.Header.Get("Content-Type"), "text/javascript") {
		t.Errorf("asset = %d %v", res.StatusCode, res.Header)
	}
	res, _ = do(h, "GET", "/favicon.svg")
	if res.StatusCode != 200 || res.Header.Get("Cache-Control") != "no-cache" {
		t.Errorf("favicon = %d %v", res.StatusCode, res.Header)
	}
	if res, _ := do(h, "GET", "/assets/missing.js"); res.StatusCode != 404 {
		t.Errorf("missing asset = %d", res.StatusCode)
	}
	if res, _ := do(h, "HEAD", "/"); res.StatusCode != 200 {
		t.Errorf("HEAD / = %d", res.StatusCode)
	}
	if res, _ := do(h, "POST", "/"); res.StatusCode != 405 {
		t.Errorf("POST / = %d", res.StatusCode)
	}
}

func TestPublicPagesProtectReferrers(t *testing.T) {
	h := HandlerFS(testFS())
	for _, p := range []string{"/s/secret", "/u/secret"} {
		res, body := do(h, "GET", p)
		if res.StatusCode != 200 || body != "<html>app</html>" ||
			res.Header.Get("Referrer-Policy") != "no-referrer" || res.Header.Get("X-Robots-Tag") != "noindex, nofollow" {
			t.Errorf("GET %s = %d %v %q", p, res.StatusCode, res.Header, body)
		}
	}
}

func TestNotBuilt(t *testing.T) {
	h := HandlerFS(fstest.MapFS{})
	res, body := do(h, "GET", "/")
	if res.StatusCode != 200 || !strings.Contains(body, "UI not built") {
		t.Errorf("GET / = %d %q", res.StatusCode, body)
	}
	if res, _ := do(h, "GET", "/assets/x.js"); res.StatusCode != 404 {
		t.Errorf("asset = %d", res.StatusCode)
	}
}

func TestRedirects(t *testing.T) {
	h := HandlerFS(testFS())
	for from, to := range map[string]string{
		"/shared/abc":          "/s/abc",
		"/shared/folder/abc":   "/s/abc",
		"/upload/abc":          "/u/abc",
		"/dashboard":           "/",
		"/dashboard/buckets/1": "/",
		"/auth/signin":         "/signin",
		"/shared/abc?x=1":      "/s/abc",
		"/shared/a%3Fb":        "/s/a%3Fb",
		"/upload/a%23b":        "/u/a%23b",
	} {
		res, _ := do(h, "GET", from)
		if res.StatusCode != 301 || res.Header.Get("Location") != to {
			t.Errorf("%s = %d %q, want 301 %q", from, res.StatusCode, res.Header.Get("Location"), to)
		}
	}
	for _, p := range []string{"/shared", "/shared/"} {
		if res, body := do(h, "GET", p); res.StatusCode != 200 || body != "<html>app</html>" {
			t.Errorf("%s = %d %q, want index.html", p, res.StatusCode, body)
		}
	}
}
