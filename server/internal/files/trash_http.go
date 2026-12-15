package files

import (
	"net/http"
	"strconv"

	"github.com/flexibuckets/flexibuckets/server/internal/httpx"
)

func (h *Handler) trashRoutes(r func(string, http.HandlerFunc)) {
	r("GET /api/v2/buckets/{id}/trash", h.listTrash)
	r("DELETE /api/v2/buckets/{id}/trash", h.emptyTrash)
	for _, kind := range []string{KindFile, KindFolder} {
		r("POST /api/v2/trash/"+kind+"s/{id}/restore", h.restore(kind))
		r("DELETE /api/v2/trash/"+kind+"s/{id}", h.purgeItem(kind))
	}
}

func (h *Handler) listTrash(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	l, err := h.svc.ListTrash(r.Context(), h.actor(r).UserID, r.PathValue("id"), q.Get("cursor"), limit)
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, l)
}

func (h *Handler) emptyTrash(w http.ResponseWriter, r *http.Request) {
	res, err := h.svc.EmptyTrash(r.Context(), h.actor(r), r.PathValue("id"))
	if err != nil {
		h.fail(w, err)
		return
	}
	status := http.StatusOK
	if len(res.Failed) > 0 {
		status = http.StatusMultiStatus
	}
	httpx.JSON(w, status, res)
}

func (h *Handler) restore(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res, err := h.svc.Restore(r.Context(), h.actor(r), kind, r.PathValue("id"))
		if err != nil {
			h.fail(w, err)
			return
		}
		httpx.JSON(w, http.StatusOK, res)
	}
}

func (h *Handler) purgeItem(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res, err := h.svc.PurgeItem(r.Context(), h.actor(r), kind, r.PathValue("id"))
		if err != nil {
			h.fail(w, err)
			return
		}
		status := http.StatusOK
		if len(res.Failed) > 0 {
			status = http.StatusMultiStatus
		}
		httpx.JSON(w, status, res)
	}
}
