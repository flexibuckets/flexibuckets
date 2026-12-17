package devices

import (
	"net/http"
	"strconv"

	"github.com/flexibuckets/flexibuckets/server/internal/httpx"
)

// reader admits only devices whose owner turned reading on. The device's write
// scope and bucket write policies do not limit reads: what a device can read is
// whatever its owner can, which files.Service re-checks on every call.
func (h *Handler) reader(next func(http.ResponseWriter, *http.Request, Device)) http.HandlerFunc {
	return h.device(func(w http.ResponseWriter, r *http.Request, d Device) {
		if !d.CanRead {
			httpx.Error(w, http.StatusForbidden, "Reading is turned off for this device")
			return
		}
		next(w, r, d)
	})
}

func (h *Handler) browseBuckets(w http.ResponseWriter, r *http.Request, d Device) {
	bs, err := h.buckets.List(r.Context(), d.UserID)
	if err != nil {
		h.fail(w, err)
		return
	}
	out := make([]map[string]any, 0, len(bs))
	for _, b := range bs {
		out = append(out, map[string]any{"id": b.ID, "name": b.Name, "permission": b.Access.Permission})
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"buckets": out})
}

func (h *Handler) browseList(w http.ResponseWriter, r *http.Request, d Device) {
	q := r.URL.Query()
	var folder *string
	if v := q.Get("folder"); v != "" {
		folder = &v
	}
	limit, _ := strconv.Atoi(q.Get("limit"))
	out, err := h.files.List(r.Context(), d.UserID, r.PathValue("id"), folder, q.Get("cursor"), limit)
	if err != nil {
		h.fileError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, out)
}

func (h *Handler) browseDownload(w http.ResponseWriter, r *http.Request, d Device) {
	out, err := h.files.DownloadURL(r.Context(), h.deviceActor(r, d), r.PathValue("id"), false)
	if err != nil {
		h.fileError(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, out)
}
