// Package site holds the server's public URL. It starts as PUBLIC_URL and
// changes when an admin sets a domain in the app, so share links, reset
// links and the CORS default follow without a restart.
package site

import (
	"strings"
	"sync/atomic"
)

type Site struct {
	env string
	app atomic.Pointer[string]
}

func New(envURL string) *Site { return &Site{env: strings.TrimRight(envURL, "/")} }

// URL is the domain set in the app if there is one, else PUBLIC_URL.
func (s *Site) URL() string {
	if s == nil {
		return ""
	}
	if p := s.app.Load(); p != nil && *p != "" {
		return *p
	}
	return s.env
}

// EnvURL is PUBLIC_URL as configured.
func (s *Site) EnvURL() string { return s.env }

// Set replaces the app's URL; "" falls back to PUBLIC_URL.
func (s *Site) Set(u string) {
	u = strings.TrimRight(u, "/")
	s.app.Store(&u)
}

// Origins are every origin the server answers on: the current URL and
// PUBLIC_URL, which may differ while a domain is being moved.
func (s *Site) Origins() []string {
	var out []string
	for _, u := range []string{s.URL(), s.env} {
		if u != "" && (len(out) == 0 || !strings.EqualFold(out[0], u)) {
			out = append(out, u)
		}
	}
	return out
}
