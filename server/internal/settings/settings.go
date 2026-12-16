// Package settings serves the instance settings an admin can change in the
// app (v1's "settings" row): sign-ups and the domain. It also shows the
// settings that come from the environment, read-only.
package settings

import (
	"context"
	"log/slog"
	"net/http"
	"sync"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/flexibuckets/flexibuckets/server/internal/audit"
	"github.com/flexibuckets/flexibuckets/server/internal/auth"
	"github.com/flexibuckets/flexibuckets/server/internal/httpx"
	"github.com/flexibuckets/flexibuckets/server/internal/site"
)

// Server is the part set by environment variables, shown read-only.
type Server struct {
	Version             string `json:"version"`
	PublicURL           string `json:"publicUrl"`
	DeploymentMode      string `json:"deploymentMode"`
	TrashRetentionHours int    `json:"trashRetentionHours"` // 0: trash off
	MaxBucketsPerUser   int    `json:"maxBucketsPerUser"`
	WebhookAllowPrivate bool   `json:"webhookAllowPrivate"`
}

type Options struct {
	Server          Server
	EmailConfigured func(context.Context) bool
	Audit           audit.Logger
	Logger          *slog.Logger
	TrustProxy      bool
	Domain          DomainOptions
}

type Handler struct {
	pool   *pgxpool.Pool
	o      Options
	probes probes
	corsMu sync.Mutex
}

func NewHandler(pool *pgxpool.Pool, o Options) *Handler {
	if o.Audit == nil {
		o.Audit = audit.Nop{}
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.Domain.Site == nil {
		o.Domain.Site = site.New(o.Server.PublicURL)
	}
	return &Handler{pool: pool, o: o}
}

// Routes needs an admin with a session.
func (h *Handler) Routes(mux *http.ServeMux, requireAdmin func(http.Handler) http.Handler) {
	mux.Handle("GET /api/v2/settings", requireAdmin(http.HandlerFunc(h.get)))
	mux.Handle("PATCH /api/v2/settings", requireAdmin(http.HandlerFunc(h.patch)))
	mux.Handle("GET /api/v2/settings/domain", requireAdmin(http.HandlerFunc(h.getDomain)))
	mux.Handle("PUT /api/v2/settings/domain", requireAdmin(http.HandlerFunc(h.putDomain)))
	mux.Handle("DELETE /api/v2/settings/domain", requireAdmin(http.HandlerFunc(h.deleteDomain)))
	mux.Handle("POST /api/v2/settings/domain/check", requireAdmin(http.HandlerFunc(h.checkDomain)))
	mux.Handle("POST /api/v2/settings/domain/cors-sync", requireAdmin(http.HandlerFunc(h.resyncCORS)))
	mux.HandleFunc("GET /api/v2/health/probe/{token}", h.probe)
}

type view struct {
	AllowSignups    bool   `json:"allowSignups"`
	EmailConfigured bool   `json:"emailConfigured"`
	Server          Server `json:"server"`
}

func (h *Handler) load(ctx context.Context) (view, error) {
	v := view{Server: h.o.Server}
	v.Server.PublicURL = h.o.Domain.Site.URL()
	if err := h.pool.QueryRow(ctx, `SELECT COALESCE((SELECT "allowSignups" FROM "settings" WHERE "id" = 'default'), false)`).
		Scan(&v.AllowSignups); err != nil {
		return view{}, err
	}
	if h.o.EmailConfigured != nil {
		v.EmailConfigured = h.o.EmailConfigured(ctx)
	}
	return v, nil
}

func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	v, err := h.load(r.Context())
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"settings": v})
}

func (h *Handler) patch(w http.ResponseWriter, r *http.Request) {
	var in struct {
		AllowSignups *bool `json:"allowSignups"`
	}
	if !httpx.Decode(w, r, &in, 4<<10) {
		return
	}
	if in.AllowSignups != nil {
		if _, err := h.pool.Exec(r.Context(), `INSERT INTO "settings" ("id", "allowSignups", "updatedAt")
			VALUES ('default', $1, (now() AT TIME ZONE 'UTC'))
			ON CONFLICT ("id") DO UPDATE SET "allowSignups" = EXCLUDED."allowSignups", "updatedAt" = EXCLUDED."updatedAt"`,
			*in.AllowSignups); err != nil {
			h.fail(w, err)
			return
		}
		p, _ := auth.FromContext(r.Context())
		h.o.Audit.Log(r.Context(), audit.Entry{UserID: p.User.ID, Action: "SETTINGS_UPDATE", ResourceType: "settings",
			ResourceID: "default", ResourceName: "signups", Details: map[string]any{"allowSignups": *in.AllowSignups},
			IP: auth.ClientIP(r, h.o.TrustProxy), UserAgent: r.UserAgent()})
	}
	v, err := h.load(r.Context())
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"settings": v})
}

func (h *Handler) fail(w http.ResponseWriter, err error) {
	h.o.Logger.Error("settings", "err", err)
	httpx.Error(w, http.StatusInternalServerError, "Something went wrong")
}
