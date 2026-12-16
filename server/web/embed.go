// Package web serves the embedded single-page UI.
package web

import (
	"bytes"
	"embed"
	"io/fs"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"
)

//go:embed all:ui
var embedded embed.FS

const cspValue = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; " +
	"img-src 'self' data: blob: https: http:; media-src 'self' blob: https: http:; " +
	"connect-src 'self' https: http:; font-src 'self'; frame-src 'self' https: http:; frame-ancestors 'none'; base-uri 'self'; form-action 'self'"

const notBuilt = `<!doctype html><meta charset="utf-8"><title>FlexiBuckets</title>
<body style="font-family:system-ui,sans-serif;max-width:40rem;margin:4rem auto;padding:0 1rem">
<h1>UI not built</h1><p>Run <code>bun run build</code> in <code>web/</code>, then rebuild the server.</p></body>`

// Handler serves the UI embedded at build time.
func Handler() http.Handler {
	sub, err := fs.Sub(embedded, "ui/dist")
	if err != nil {
		sub = embedded
	}
	return HandlerFS(sub)
}

// HandlerFS serves a built UI from fsys: real files as-is, any other path as
// index.html so client-side routes work, and the v1 URLs as redirects.
func HandlerFS(fsys fs.FS) http.Handler {
	index, indexErr := fs.ReadFile(fsys, "index.html")
	if indexErr != nil {
		index = []byte(notBuilt)
	}
	serveIndex := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeContent(w, r, "index.html", time.Time{}, bytes.NewReader(index))
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hd := w.Header()
		hd.Set("Content-Security-Policy", cspValue)
		hd.Set("Referrer-Policy", "same-origin")
		p := path.Clean("/" + r.URL.Path)
		if strings.HasPrefix(p, "/s/") || strings.HasPrefix(p, "/u/") {
			hd.Set("Referrer-Policy", "no-referrer")
			hd.Set("X-Robots-Tag", "noindex, nofollow")
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			hd.Set("Allow", "GET, HEAD")
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if to, ok := redirectFor(r.URL.Path); ok {
			http.Redirect(w, r, to, http.StatusMovedPermanently)
			return
		}
		isAsset := strings.HasPrefix(p, "/assets/")
		name := strings.TrimPrefix(p, "/")
		if name != "" && fs.ValidPath(name) {
			if st, err := fs.Stat(fsys, name); err == nil && !st.IsDir() {
				if isAsset {
					hd.Set("Cache-Control", "public, max-age=31536000, immutable")
				} else {
					hd.Set("Cache-Control", "no-cache")
				}
				http.ServeFileFS(w, r, fsys, name)
				return
			}
		}
		if isAsset {
			http.NotFound(w, r)
			return
		}
		serveIndex(w, r)
	})
}

// redirectFor maps v1 page URLs to their v2 equivalents. Only share links with
// a token move; /shared itself is an app page.
func redirectFor(urlPath string) (string, bool) {
	switch {
	case strings.HasPrefix(urlPath, "/shared/folder/"):
		if t := strings.TrimPrefix(urlPath, "/shared/folder/"); t != "" && !strings.Contains(t, "/") {
			return "/s/" + url.PathEscape(t), true
		}
	case strings.HasPrefix(urlPath, "/shared/"):
		if t := strings.TrimPrefix(urlPath, "/shared/"); t != "" && !strings.Contains(t, "/") {
			return "/s/" + url.PathEscape(t), true
		}
	case strings.HasPrefix(urlPath, "/upload/"):
		if t := strings.TrimPrefix(urlPath, "/upload/"); t != "" && !strings.Contains(t, "/") {
			return "/u/" + url.PathEscape(t), true
		}
	case urlPath == "/dashboard" || strings.HasPrefix(urlPath, "/dashboard/"):
		return "/", true
	case urlPath == "/auth/signin":
		return "/signin", true
	}
	return "", false
}
