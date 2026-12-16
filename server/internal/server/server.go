// Package server wires the HTTP routes and middleware together.
package server

import (
	"log/slog"
	"net/http"
	"path"
	"runtime/debug"
	"strings"
	"time"

	"github.com/flexibuckets/flexibuckets/server/internal/apikeys"
	"github.com/flexibuckets/flexibuckets/server/internal/audit"
	"github.com/flexibuckets/flexibuckets/server/internal/auth"
	"github.com/flexibuckets/flexibuckets/server/internal/backup"
	"github.com/flexibuckets/flexibuckets/server/internal/buckets"
	"github.com/flexibuckets/flexibuckets/server/internal/devices"
	"github.com/flexibuckets/flexibuckets/server/internal/email"
	"github.com/flexibuckets/flexibuckets/server/internal/files"
	"github.com/flexibuckets/flexibuckets/server/internal/httpx"
	"github.com/flexibuckets/flexibuckets/server/internal/settings"
	"github.com/flexibuckets/flexibuckets/server/internal/stats"
	"github.com/flexibuckets/flexibuckets/server/internal/system"
	"github.com/flexibuckets/flexibuckets/server/internal/teams"
	"github.com/flexibuckets/flexibuckets/server/internal/webhooks"
)

type Deps struct {
	Auth     *auth.Handler
	Buckets  *buckets.Handler
	Files    *files.Handler
	Teams    *teams.Handler
	APIKeys  *apikeys.Handler
	Webhooks *webhooks.Handler
	Email    *email.Handler
	Settings *settings.Handler
	Stats    *stats.Handler
	Backup   *backup.Handler
	Audit    *audit.Handler
	System   *system.Handler
	Devices  *devices.Handler
	UI       http.Handler
	Logger   *slog.Logger
	Version  string
}

// New returns the root handler.
func New(d Deps) http.Handler {
	mux := http.NewServeMux()
	if d.System != nil {
		d.System.Routes(mux, d.Auth.RequireAdmin)
	} else {
		mux.HandleFunc("GET /api/v2/health", func(w http.ResponseWriter, r *http.Request) {
			httpx.JSON(w, http.StatusOK, map[string]string{"status": "ok", "version": d.Version})
		})
	}
	if d.Backup != nil {
		d.Backup.Routes(mux, d.Auth.RequireAdminSession)
	}
	if d.Devices != nil {
		d.Devices.Routes(mux, d.Auth.RequireSession)
	}
	if d.Audit != nil {
		d.Audit.Routes(mux, d.Auth.RequireUser)
	}
	d.Auth.Routes(mux)
	if d.Buckets != nil {
		d.Buckets.Routes(mux, d.Auth.RequireUser)
	}
	if d.Files != nil {
		d.Files.Routes(mux, d.Auth.RequireUser)
	}
	if d.Teams != nil {
		d.Teams.Routes(mux, d.Auth.RequireUser)
	}
	if d.APIKeys != nil {
		d.APIKeys.Routes(mux, d.Auth.RequireSession)
	}
	if d.Webhooks != nil {
		d.Webhooks.Routes(mux, d.Auth.RequireSession)
	}
	if d.Email != nil {
		d.Email.Routes(mux, d.Auth.RequireAdminSession)
	}
	if d.Settings != nil {
		d.Settings.Routes(mux, d.Auth.RequireAdminSession)
	}
	if d.Stats != nil {
		d.Stats.Routes(mux, d.Auth.RequireUser, d.Auth.RequireAdmin)
	}
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		httpx.Error(w, http.StatusNotFound, "Not found")
	})
	// The UI is static and public, so it sits outside Authenticate: a database
	// outage or a proxy's Authorization header must not stop the SPA loading.
	var api http.Handler = d.Auth.Authenticate(mux)
	if d.Devices != nil {
		userAPI := api
		api = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Device endpoints authenticate their own scoped bearer tokens.
			if strings.HasPrefix(path.Clean(r.URL.Path), "/api/v2/device/") {
				mux.ServeHTTP(w, r)
				return
			}
			userAPI.ServeHTTP(w, r)
		})
	}
	var h http.Handler = api
	if d.UI != nil {
		ui := d.UI
		h = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Decide on the cleaned path so /x/../api/... can't reach the UI.
			if p := path.Clean("/" + r.URL.Path); p == "/api" || strings.HasPrefix(p, "/api/") {
				api.ServeHTTP(w, r)
				return
			}
			ui.ServeHTTP(w, r)
		})
	}
	h = securityHeaders(h)
	h = recoverer(d.Logger, h)
	h = accessLog(d.Logger, h)
	return h
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hd := w.Header()
		hd.Set("X-Content-Type-Options", "nosniff")
		hd.Set("X-Frame-Options", "DENY")
		hd.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		next.ServeHTTP(w, r)
	})
}

func recoverer(log *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				if v == http.ErrAbortHandler {
					panic(v)
				}
				log.Error("panic in handler", "panic", v, "path", r.URL.Path, "stack", string(debug.Stack()))
				httpx.Error(w, http.StatusInternalServerError, "Something went wrong")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

func accessLog(log *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		log.Info("request", "method", r.Method, "path", r.URL.Path, "status", rec.status, "dur", time.Since(start).Round(time.Microsecond))
	})
}
