package apikeys

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/flexibuckets/flexibuckets/server/internal/auth"
	"github.com/flexibuckets/flexibuckets/server/internal/httpx"
)

type HTTPOptions struct {
	Logger     *slog.Logger
	TrustProxy bool
}

type Handler struct {
	svc        *Service
	log        *slog.Logger
	trustProxy bool
}

func NewHandler(svc *Service, o HTTPOptions) *Handler {
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	return &Handler{svc: svc, log: o.Logger, trustProxy: o.TrustProxy}
}

const maxBody = 16 << 10

// Routes registers the endpoints. requireSession must refuse API keys: a
// key must not be able to make, see or rotate keys.
func (h *Handler) Routes(mux *http.ServeMux, requireSession func(http.Handler) http.Handler) {
	r := func(pattern string, f http.HandlerFunc) { mux.Handle(pattern, requireSession(f)) }
	r("GET /api/v2/api-keys", h.list)
	r("POST /api/v2/api-keys", h.create)
	r("PATCH /api/v2/api-keys/{id}", h.update)
	r("POST /api/v2/api-keys/{id}/regenerate", h.regenerate)
	r("DELETE /api/v2/api-keys/{id}", h.delete)
}

func (h *Handler) actor(r *http.Request) Actor {
	p, _ := auth.FromContext(r.Context())
	return Actor{UserID: p.User.ID, IP: auth.ClientIP(r, h.trustProxy), UserAgent: r.UserAgent()}
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.List(r.Context(), h.actor(r).UserID)
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"apiKeys": out})
}

func (h *Handler) create(w http.ResponseWriter, r *http.Request) {
	var in Input
	if !httpx.Decode(w, r, &in, maxBody) {
		return
	}
	k, err := h.svc.Create(r.Context(), h.actor(r), in)
	if err != nil {
		h.fail(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.JSON(w, http.StatusCreated, map[string]any{"apiKey": k})
}

func (h *Handler) update(w http.ResponseWriter, r *http.Request) {
	var in Input
	if !httpx.Decode(w, r, &in, maxBody) {
		return
	}
	k, err := h.svc.Update(r.Context(), h.actor(r), r.PathValue("id"), in)
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"apiKey": k})
}

func (h *Handler) regenerate(w http.ResponseWriter, r *http.Request) {
	k, err := h.svc.Regenerate(r.Context(), h.actor(r), r.PathValue("id"))
	if err != nil {
		h.fail(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.JSON(w, http.StatusOK, map[string]any{"apiKey": k})
}

func (h *Handler) delete(w http.ResponseWriter, r *http.Request) {
	if err := h.svc.Delete(r.Context(), h.actor(r), r.PathValue("id")); err != nil {
		h.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) fail(w http.ResponseWriter, err error) {
	var ve *ValidationError
	switch {
	case errors.As(err, &ve):
		httpx.ErrorCode(w, http.StatusBadRequest, "invalid", ve.Msg)
	case errors.Is(err, ErrNotFound):
		httpx.Error(w, http.StatusNotFound, "API key not found")
	case errors.Is(err, ErrTooMany):
		httpx.ErrorCode(w, http.StatusConflict, "too_many", "You have 50 API keys; delete one first.")
	default:
		h.log.Error("api keys", "err", err)
		httpx.Error(w, http.StatusInternalServerError, "Something went wrong")
	}
}
