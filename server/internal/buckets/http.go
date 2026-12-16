package buckets

import (
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/flexibuckets/flexibuckets/server/internal/auth"
	"github.com/flexibuckets/flexibuckets/server/internal/httpx"
	"github.com/flexibuckets/flexibuckets/server/internal/s3x"
)

type Handler struct {
	svc        *Service
	log        *slog.Logger
	trustProxy bool
	// publicURL is the default CORS origin when the request has none.
	publicURL func() string
}

type HTTPOptions struct {
	Logger     *slog.Logger
	TrustProxy bool
	PublicURL  string
	// PublicURLFn, if set, is used instead of PublicURL.
	PublicURLFn func() string
}

func NewHandler(svc *Service, o HTTPOptions) *Handler {
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	h := &Handler{svc: svc, log: o.Logger, trustProxy: o.TrustProxy, publicURL: func() string { return o.PublicURL }}
	if o.PublicURLFn != nil {
		h.publicURL = o.PublicURLFn
	}
	return h
}

// Routes registers the endpoints. require wraps a handler so it needs a
// signed-in user (session or API key).
func (h *Handler) Routes(mux *http.ServeMux, require func(http.Handler) http.Handler) {
	r := func(pattern string, f http.HandlerFunc) { mux.Handle(pattern, require(f)) }
	r("GET /api/v2/buckets", h.list)
	r("POST /api/v2/buckets", h.create)
	r("POST /api/v2/buckets/verify", h.verify)
	r("GET /api/v2/buckets/{id}", h.get)
	r("PATCH /api/v2/buckets/{id}", h.update)
	r("DELETE /api/v2/buckets/{id}", h.delete)
	r("POST /api/v2/buckets/{id}/cors", h.cors)
	r("GET /api/v2/buckets/{id}/usage", h.usage)

	// v1 public API, same paths and response shapes.
	r("GET /api/v1/buckets", h.v1List)
	r("GET /api/v1/buckets/{id}", h.v1Get)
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
	httpx.JSON(w, http.StatusOK, map[string]any{"buckets": out})
}

const maxBody = 16 << 10

func (h *Handler) create(w http.ResponseWriter, r *http.Request) {
	var in Input
	if !httpx.Decode(w, r, &in, maxBody) {
		return
	}
	v, cors, err := h.svc.Create(r.Context(), h.actor(r), in)
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, map[string]any{"bucket": v, "cors": cors})
}

func (h *Handler) verify(w http.ResponseWriter, r *http.Request) {
	var in Input
	if !httpx.Decode(w, r, &in, maxBody) {
		return
	}
	if err := h.svc.Verify(r.Context(), in); err != nil {
		h.fail(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	d, err := h.svc.Get(r.Context(), h.actor(r).UserID, r.PathValue("id"))
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"bucket": d})
}

func (h *Handler) update(w http.ResponseWriter, r *http.Request) {
	var p Patch
	if !httpx.Decode(w, r, &p, maxBody) {
		return
	}
	v, err := h.svc.Update(r.Context(), h.actor(r), r.PathValue("id"), p)
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"bucket": v})
}

func (h *Handler) delete(w http.ResponseWriter, r *http.Request) {
	if err := h.svc.Delete(r.Context(), h.actor(r), r.PathValue("id")); err != nil {
		h.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) cors(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Origins []string `json:"origins"`
	}
	if r.ContentLength != 0 {
		if !httpx.Decode(w, r, &in, maxBody) {
			return
		}
	}
	if len(in.Origins) == 0 {
		// Default to where the web UI is served from.
		switch {
		case h.publicURL() != "":
			in.Origins = []string{h.publicURL()}
		case r.Header.Get("Origin") != "":
			in.Origins = []string{r.Header.Get("Origin")}
		default:
			httpx.Error(w, http.StatusBadRequest, "Give the origins to allow, or set PUBLIC_URL")
			return
		}
	}
	res, err := h.svc.ConfigureCORS(r.Context(), h.actor(r), r.PathValue("id"), in.Origins)
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, res)
}

func (h *Handler) usage(w http.ResponseWriter, r *http.Request) {
	u, err := h.svc.Usage(r.Context(), h.actor(r).UserID, r.PathValue("id"))
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, u)
}

// v1Bucket matches the v1 GET /api/v1/buckets item.
type v1Bucket struct {
	ID          string    `json:"id"`
	Bucket      string    `json:"bucket"`
	Region      string    `json:"region"`
	Provider    *string   `json:"provider"`
	EndpointURL string    `json:"endpointUrl"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
	UserID      string    `json:"userId"`
}

func optional(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// v1 listed only buckets the user owns.
func (h *Handler) v1List(w http.ResponseWriter, r *http.Request) {
	userID := h.actor(r).UserID
	views, err := h.svc.List(r.Context(), userID)
	if err != nil {
		h.fail(w, err)
		return
	}
	out := []v1Bucket{}
	for _, v := range views {
		if v.Access.Role == "owner" {
			out = append(out, v1Bucket{ID: v.ID, Bucket: v.Bucket, Region: v.Region, Provider: optional(v.Provider),
				EndpointURL: v.Endpoint, CreatedAt: v.CreatedAt, UpdatedAt: v.UpdatedAt, UserID: userID})
		}
	}
	httpx.JSON(w, http.StatusOK, out)
}

func (h *Handler) v1Get(w http.ResponseWriter, r *http.Request) {
	d, err := h.svc.Get(r.Context(), h.actor(r).UserID, r.PathValue("id"))
	if err != nil || d.Access.Role != "owner" {
		if err != nil && !errors.Is(err, ErrNotFound) {
			h.fail(w, err)
			return
		}
		httpx.Error(w, http.StatusNotFound, "Bucket not found")
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{
		"id": d.ID, "name": d.Bucket, "endpointUrl": d.Endpoint, "region": d.Region,
		"provider": optional(d.Provider), "fileCount": d.Counts.Files, "folderCount": d.Counts.Folders,
		"createdAt": d.CreatedAt,
	})
}

func (h *Handler) fail(w http.ResponseWriter, err error) {
	var ve *ValidationError
	var se *s3x.Error
	switch {
	case errors.As(err, &ve):
		httpx.Error(w, http.StatusBadRequest, ve.Msg)
	case errors.As(err, &se):
		// The bucket could not be reached with these details.
		httpx.ErrorCode(w, http.StatusUnprocessableEntity, se.Code, se.Message)
	case errors.Is(err, ErrNotFound):
		httpx.Error(w, http.StatusNotFound, "Bucket not found")
	case errors.Is(err, ErrForbidden):
		httpx.Error(w, http.StatusForbidden, "Only the bucket owner can do that")
	case errors.Is(err, ErrLimit):
		httpx.ErrorCode(w, http.StatusForbidden, "bucket_limit", "You have reached the maximum number of buckets")
	case errors.Is(err, ErrDuplicate):
		httpx.ErrorCode(w, http.StatusConflict, "duplicate", "A bucket with these credentials is already connected")
	default:
		h.log.Error("bucket request failed", "err", err)
		httpx.Error(w, http.StatusInternalServerError, "Something went wrong")
	}
}
