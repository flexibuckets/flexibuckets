package files

import (
	"errors"
	"net/http"

	"github.com/flexibuckets/flexibuckets/server/internal/httpx"
)

func (h *Handler) uploadLinkRoutes(mux *http.ServeMux, r func(string, http.HandlerFunc)) {
	r("GET /api/v2/upload-links", h.listUploadLinks)
	r("POST /api/v2/buckets/{id}/upload-links", h.createUploadLink)
	r("PATCH /api/v2/upload-links/{id}", h.updateUploadLink)
	r("DELETE /api/v2/upload-links/{id}", h.deleteUploadLink)

	// Public: anyone with the token.
	base := "/api/v2/public/upload-links/{token}"
	mux.HandleFunc("GET "+base, h.publicUploadLink)
	mux.HandleFunc("POST "+base+"/uploads", h.publicStartUpload)
	mux.HandleFunc("GET "+base+"/uploads/{uploadId}", h.publicUploadStatus)
	mux.HandleFunc("POST "+base+"/uploads/{uploadId}/sign", h.publicSignParts)
	mux.HandleFunc("POST "+base+"/uploads/{uploadId}/complete", h.publicCompleteUpload)
	mux.HandleFunc("DELETE "+base+"/uploads/{uploadId}", h.publicAbortUpload)

	// v1's info endpoint, same shape. v1's submit endpoint, which sent the
	// files through the server, is replaced by the upload flow above.
	mux.HandleFunc("GET /api/public-upload/info/{token}", h.v1UploadLinkInfo)
}

func (h *Handler) listUploadLinks(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.ListUploadLinks(r.Context(), h.actor(r).UserID)
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"uploadLinks": out})
}

func (h *Handler) createUploadLink(w http.ResponseWriter, r *http.Request) {
	var in UploadLinkInput
	if r.ContentLength != 0 && !httpx.Decode(w, r, &in, maxBody) {
		return
	}
	l, err := h.svc.CreateUploadLink(r.Context(), h.actor(r), r.PathValue("id"), in)
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, map[string]any{"uploadLink": l})
}

func (h *Handler) updateUploadLink(w http.ResponseWriter, r *http.Request) {
	var in UploadLinkInput
	if !httpx.Decode(w, r, &in, maxBody) {
		return
	}
	l, err := h.svc.UpdateUploadLink(r.Context(), h.actor(r), r.PathValue("id"), in)
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"uploadLink": l})
}

func (h *Handler) deleteUploadLink(w http.ResponseWriter, r *http.Request) {
	if err := h.svc.DeleteUploadLink(r.Context(), h.actor(r), r.PathValue("id")); err != nil {
		h.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) publicUploadLink(w http.ResponseWriter, r *http.Request) {
	ip, ok := h.guard(w, r)
	if !ok {
		return
	}
	noIndex(w)
	l, err := h.svc.OpenUploadLink(r.Context(), r.PathValue("token"))
	if err != nil {
		h.publicFail(w, ip, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"uploadLink": l})
}

func (h *Handler) publicStartUpload(w http.ResponseWriter, r *http.Request) {
	ip, ok := h.guard(w, r)
	if !ok {
		return
	}
	var in PublicUploadInput
	if !httpx.Decode(w, r, &in, maxBody) {
		return
	}
	u, err := h.svc.StartPublicUpload(r.Context(), r.PathValue("token"), ip, in)
	if err != nil {
		h.publicFail(w, ip, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, map[string]any{"upload": u})
}

func (h *Handler) publicUploadStatus(w http.ResponseWriter, r *http.Request) {
	ip, ok := h.guard(w, r)
	if !ok {
		return
	}
	u, err := h.svc.PublicUploadStatus(r.Context(), r.PathValue("token"), r.PathValue("uploadId"))
	if err != nil {
		h.publicFail(w, ip, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"upload": u})
}

func (h *Handler) publicSignParts(w http.ResponseWriter, r *http.Request) {
	ip, ok := h.guard(w, r)
	if !ok {
		return
	}
	var in struct {
		Parts []int `json:"parts"`
	}
	if r.ContentLength != 0 && !httpx.Decode(w, r, &in, maxBody) {
		return
	}
	u, err := h.svc.SignPublicParts(r.Context(), r.PathValue("token"), r.PathValue("uploadId"), in.Parts)
	if err != nil {
		h.publicFail(w, ip, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"upload": u})
}

func (h *Handler) publicCompleteUpload(w http.ResponseWriter, r *http.Request) {
	ip, ok := h.guard(w, r)
	if !ok {
		return
	}
	f, err := h.svc.CompletePublicUpload(r.Context(), r.PathValue("token"), r.PathValue("uploadId"), ip)
	if err != nil {
		h.publicFail(w, ip, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"file": f})
}

func (h *Handler) publicAbortUpload(w http.ResponseWriter, r *http.Request) {
	ip, ok := h.guard(w, r)
	if !ok {
		return
	}
	if err := h.svc.AbortPublicUpload(r.Context(), r.PathValue("token"), r.PathValue("uploadId")); err != nil {
		h.publicFail(w, ip, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// v1UploadLinkInfo is v1's GET /api/public-upload/info/<token>.
func (h *Handler) v1UploadLinkInfo(w http.ResponseWriter, r *http.Request) {
	ip, ok := h.guard(w, r)
	if !ok {
		return
	}
	noIndex(w)
	ctx := r.Context()
	if _, err := h.svc.OpenUploadLink(ctx, r.PathValue("token")); err != nil {
		switch {
		case errors.Is(err, ErrNotFound):
			h.misses.Fail(ip)
			httpx.Error(w, http.StatusNotFound, "Invalid upload link")
		case errors.Is(err, ErrExpired):
			httpx.Error(w, http.StatusGone, "This upload link has expired")
		case errors.Is(err, ErrLinkFull):
			httpx.Error(w, http.StatusForbidden, "Upload limit reached for this link")
		default:
			h.fail(w, err)
		}
		return
	}
	l, err := h.svc.store.UploadLinkByToken(ctx, r.PathValue("token"))
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{
		"maxFileSize": l.MaxFileSize, "maxFileCount": l.MaxFileCount, "currentFileCount": l.Count,
		"allowedTypes": l.AllowedTypes, "isExpired": l.Disabled, "expiresAt": l.ExpiresAt,
	})
}
