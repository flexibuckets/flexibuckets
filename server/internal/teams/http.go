package teams

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/flexibuckets/flexibuckets/server/internal/auth"
	"github.com/flexibuckets/flexibuckets/server/internal/httpx"
)

const maxBody = 64 << 10

type Handler struct {
	svc        *Service
	log        *slog.Logger
	trustProxy bool
}

type HTTPOptions struct {
	Logger     *slog.Logger
	TrustProxy bool
}

func NewHandler(svc *Service, o HTTPOptions) *Handler {
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	return &Handler{svc: svc, log: o.Logger, trustProxy: o.TrustProxy}
}

// Routes registers the endpoints; all need a signed-in user.
func (h *Handler) Routes(mux *http.ServeMux, require func(http.Handler) http.Handler) {
	r := func(pattern string, f http.HandlerFunc) { mux.Handle(pattern, require(f)) }
	r("GET /api/v2/teams", h.list)
	r("POST /api/v2/teams", h.create)
	r("GET /api/v2/teams/{id}", h.get)
	r("PATCH /api/v2/teams/{id}", h.update)
	r("DELETE /api/v2/teams/{id}", h.delete)

	r("POST /api/v2/teams/{id}/members", h.addMember)
	r("PATCH /api/v2/teams/{id}/members/{userId}", h.setRole)
	r("DELETE /api/v2/teams/{id}/members/{userId}", h.removeMember)
	r("POST /api/v2/teams/{id}/leave", h.leave)

	r("POST /api/v2/teams/{id}/invite-code", h.newInviteCode)
	r("DELETE /api/v2/teams/{id}/invite-code", h.disableInviteCode)
	r("GET /api/v2/invites/{code}", h.lookupInvite)
	r("POST /api/v2/invites/{code}/join", h.requestJoin)
	r("POST /api/v2/teams/{id}/requests/{requestId}/accept", h.answer(true))
	r("POST /api/v2/teams/{id}/requests/{requestId}/decline", h.answer(false))

	r("PUT /api/v2/teams/{id}/buckets/{bucketId}", h.shareBucket)
	r("DELETE /api/v2/teams/{id}/buckets/{bucketId}", h.unshareBucket)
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
	httpx.JSON(w, http.StatusOK, map[string]any{"teams": out})
}

func (h *Handler) create(w http.ResponseWriter, r *http.Request) {
	var in Input
	if !httpx.Decode(w, r, &in, maxBody) {
		return
	}
	t, err := h.svc.Create(r.Context(), h.actor(r), in)
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, map[string]any{"team": t})
}

func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	d, err := h.svc.Get(r.Context(), h.actor(r).UserID, r.PathValue("id"))
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"team": d})
}

func (h *Handler) update(w http.ResponseWriter, r *http.Request) {
	var in Input
	if !httpx.Decode(w, r, &in, maxBody) {
		return
	}
	t, err := h.svc.Update(r.Context(), h.actor(r), r.PathValue("id"), in)
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"team": t})
}

func (h *Handler) delete(w http.ResponseWriter, r *http.Request) {
	if err := h.svc.Delete(r.Context(), h.actor(r), r.PathValue("id")); err != nil {
		h.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) addMember(w http.ResponseWriter, r *http.Request) {
	var in AddInput
	if !httpx.Decode(w, r, &in, maxBody) {
		return
	}
	m, err := h.svc.AddMember(r.Context(), h.actor(r), r.PathValue("id"), in)
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, map[string]any{"member": m})
}

func (h *Handler) setRole(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Role Role `json:"role"`
	}
	if !httpx.Decode(w, r, &in, maxBody) {
		return
	}
	if in.Role == "" {
		httpx.ErrorCode(w, http.StatusBadRequest, "invalid", "Say which role (MEMBER, ADMIN or OWNER).")
		return
	}
	if err := h.svc.SetRole(r.Context(), h.actor(r), r.PathValue("id"), r.PathValue("userId"), in.Role); err != nil {
		h.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) removeMember(w http.ResponseWriter, r *http.Request) {
	if err := h.svc.RemoveMember(r.Context(), h.actor(r), r.PathValue("id"), r.PathValue("userId")); err != nil {
		h.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) leave(w http.ResponseWriter, r *http.Request) {
	act := h.actor(r)
	if err := h.svc.RemoveMember(r.Context(), act, r.PathValue("id"), act.UserID); err != nil {
		h.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) newInviteCode(w http.ResponseWriter, r *http.Request) {
	c, err := h.svc.SetInviteCode(r.Context(), h.actor(r), r.PathValue("id"), true)
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"inviteCode": c})
}

func (h *Handler) disableInviteCode(w http.ResponseWriter, r *http.Request) {
	if _, err := h.svc.SetInviteCode(r.Context(), h.actor(r), r.PathValue("id"), false); err != nil {
		h.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) lookupInvite(w http.ResponseWriter, r *http.Request) {
	in, err := h.svc.LookupInvite(r.Context(), h.actor(r).UserID, r.PathValue("code"))
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"invite": in})
}

func (h *Handler) requestJoin(w http.ResponseWriter, r *http.Request) {
	in, err := h.svc.RequestJoin(r.Context(), h.actor(r), r.PathValue("code"))
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"invite": in})
}

func (h *Handler) answer(accept bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := h.svc.AnswerRequest(r.Context(), h.actor(r), r.PathValue("id"), r.PathValue("requestId"), accept); err != nil {
			h.fail(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func (h *Handler) shareBucket(w http.ResponseWriter, r *http.Request) {
	var in BucketInput
	if r.ContentLength != 0 && !httpx.Decode(w, r, &in, maxBody) {
		return
	}
	b, err := h.svc.ShareBucket(r.Context(), h.actor(r), r.PathValue("id"), r.PathValue("bucketId"), in)
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"bucket": b})
}

func (h *Handler) unshareBucket(w http.ResponseWriter, r *http.Request) {
	if err := h.svc.UnshareBucket(r.Context(), h.actor(r), r.PathValue("id"), r.PathValue("bucketId")); err != nil {
		h.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) fail(w http.ResponseWriter, err error) {
	var ve *ValidationError
	var ce *ConflictError
	switch {
	case errors.As(err, &ve):
		httpx.ErrorCode(w, http.StatusBadRequest, "invalid", ve.Msg)
	case errors.As(err, &ce):
		httpx.ErrorCode(w, http.StatusConflict, ce.Code, ce.Msg)
	case errors.Is(err, ErrNotFound):
		httpx.ErrorCode(w, http.StatusNotFound, "not_found", "Not found")
	case errors.Is(err, ErrForbidden):
		httpx.ErrorCode(w, http.StatusForbidden, "forbidden", "Your role in this team doesn't allow that.")
	default:
		h.log.Error("team request failed", "err", err)
		httpx.Error(w, http.StatusInternalServerError, "Something went wrong")
	}
}
