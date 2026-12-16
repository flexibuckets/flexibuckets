package webhooks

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
// leaked key must not be able to send someone's activity elsewhere.
func (h *Handler) Routes(mux *http.ServeMux, requireSession func(http.Handler) http.Handler) {
	r := func(pattern string, f http.HandlerFunc) { mux.Handle(pattern, requireSession(f)) }
	r("GET /api/v2/webhooks/events", h.events)
	r("GET /api/v2/webhooks", h.list)
	r("POST /api/v2/webhooks", h.create)
	r("PATCH /api/v2/webhooks/{id}", h.update)
	r("DELETE /api/v2/webhooks/{id}", h.delete)
	r("POST /api/v2/webhooks/{id}/test", h.test)
	r("POST /api/v2/webhooks/{id}/rotate-secret", h.rotate)
	r("GET /api/v2/webhooks/{id}/deliveries", h.deliveries)
	r("POST /api/v2/webhooks/{id}/deliveries/{deliveryId}/redeliver", h.redeliver)
}

func (h *Handler) actor(r *http.Request) Actor {
	p, _ := auth.FromContext(r.Context())
	return Actor{UserID: p.User.ID, IP: auth.ClientIP(r, h.trustProxy), UserAgent: r.UserAgent()}
}

func (h *Handler) events(w http.ResponseWriter, r *http.Request) {
	httpx.JSON(w, http.StatusOK, map[string]any{"events": Events})
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.List(r.Context(), h.actor(r).UserID)
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"webhooks": out})
}

func (h *Handler) create(w http.ResponseWriter, r *http.Request) {
	var in Input
	if !httpx.Decode(w, r, &in, maxBody) {
		return
	}
	out, err := h.svc.Create(r.Context(), h.actor(r), in)
	if err != nil {
		h.fail(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.JSON(w, http.StatusCreated, map[string]any{"webhook": out})
}

func (h *Handler) update(w http.ResponseWriter, r *http.Request) {
	var in Input
	if !httpx.Decode(w, r, &in, maxBody) {
		return
	}
	out, err := h.svc.Update(r.Context(), h.actor(r), r.PathValue("id"), in)
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"webhook": out})
}

func (h *Handler) delete(w http.ResponseWriter, r *http.Request) {
	if err := h.svc.Delete(r.Context(), h.actor(r), r.PathValue("id")); err != nil {
		h.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) test(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.Test(r.Context(), h.actor(r), r.PathValue("id"))
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"result": out})
}

func (h *Handler) rotate(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.RotateSecret(r.Context(), h.actor(r), r.PathValue("id"))
	if err != nil {
		h.fail(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.JSON(w, http.StatusOK, map[string]any{"webhook": out})
}

func (h *Handler) deliveries(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.Deliveries(r.Context(), h.actor(r), r.PathValue("id"))
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"deliveries": out})
}

func (h *Handler) redeliver(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.Redeliver(r.Context(), h.actor(r), r.PathValue("id"), r.PathValue("deliveryId"))
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.JSON(w, http.StatusAccepted, map[string]any{"delivery": out})
}

func (h *Handler) fail(w http.ResponseWriter, err error) {
	var ve *ValidationError
	switch {
	case errors.As(err, &ve):
		httpx.ErrorCode(w, http.StatusBadRequest, "invalid", ve.Msg)
	case errors.Is(err, ErrNotFound):
		httpx.Error(w, http.StatusNotFound, "Webhook not found")
	case errors.Is(err, ErrTooMany):
		httpx.ErrorCode(w, http.StatusConflict, "too_many", "You have 25 webhooks; delete one first.")
	default:
		h.log.Error("webhooks", "err", err)
		httpx.Error(w, http.StatusInternalServerError, "Something went wrong")
	}
}
