// Package settings serves the instance settings an admin can change in the
// app (v1's "settings" row), and shows the ones that come from the
// environment. v1's domain settings, which rewrote the Traefik config from
// the web, are replaced by PUBLIC_URL: changing where the server answers is
// a deployment change, not a form.
package settings

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/flexibuckets/flexibuckets/server/internal/audit"
	"github.com/flexibuckets/flexibuckets/server/internal/auth"
	"github.com/flexibuckets/flexibuckets/server/internal/httpx"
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
}

type Handler struct {
	pool *pgxpool.Pool
	o    Options
}

func NewHandler(pool *pgxpool.Pool, o Options) *Handler {
	if o.Audit == nil {
		o.Audit = audit.Nop{}
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	return &Handler{pool: pool, o: o}
}

// Routes needs an admin with a session.
func (h *Handler) Routes(mux *http.ServeMux, requireAdmin func(http.Handler) http.Handler) {
	mux.Handle("GET /api/v2/settings", requireAdmin(http.HandlerFunc(h.get)))
	mux.Handle("PATCH /api/v2/settings", requireAdmin(http.HandlerFunc(h.patch)))
}

type view struct {
	AllowSignups    bool   `json:"allowSignups"`
	EmailConfigured bool   `json:"emailConfigured"`
	Server          Server `json:"server"`
}

func (h *Handler) load(ctx context.Context) (view, error) {
	v := view{Server: h.o.Server}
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
