package files

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/flexibuckets/flexibuckets/server/internal/auth"
	"github.com/flexibuckets/flexibuckets/server/internal/httpx"
	"github.com/flexibuckets/flexibuckets/server/internal/ratelimit"
	"github.com/flexibuckets/flexibuckets/server/internal/s3x"
)

type Handler struct {
	svc        *Service
	log        *slog.Logger
	trustProxy bool
	// misses counts unknown share tokens per IP.
	misses *ratelimit.Limiter
}

type HTTPOptions struct {
	Logger     *slog.Logger
	TrustProxy bool
}

func NewHandler(svc *Service, o HTTPOptions) *Handler {
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	return &Handler{svc: svc, log: o.Logger, trustProxy: o.TrustProxy, misses: ratelimit.New(60, 10*time.Minute, nil)}
}

// Routes registers the endpoints; require makes each need a signed-in user.
func (h *Handler) Routes(mux *http.ServeMux, require func(http.Handler) http.Handler) {
	r := func(pattern string, f http.HandlerFunc) { mux.Handle(pattern, require(f)) }
	r("GET /api/v2/buckets/{id}/items", h.list)
	r("GET /api/v2/buckets/{id}/search", h.search)
	r("POST /api/v2/buckets/{id}/folders", h.createFolder)
	r("POST /api/v2/buckets/{id}/import", h.importObjects)
	r("POST /api/v2/buckets/{id}/uploads", h.startUpload)

	r("GET /api/v2/uploads/{id}", h.uploadStatus)
	r("POST /api/v2/uploads/{id}/sign", h.signParts)
	r("POST /api/v2/uploads/{id}/complete", h.completeUpload)
	r("DELETE /api/v2/uploads/{id}", h.abortUpload)

	r("GET /api/v2/files/{id}", h.getFile)
	r("PATCH /api/v2/files/{id}", h.updateFile)
	r("DELETE /api/v2/files/{id}", h.deleteFile)
	r("GET /api/v2/files/{id}/download", h.download)

	r("GET /api/v2/folders/{id}", h.getFolder)
	r("PATCH /api/v2/folders/{id}", h.updateFolder)
	r("DELETE /api/v2/folders/{id}", h.deleteFolder)
	r("GET /api/v2/folders/{id}/zip", h.zip)

	h.shareRoutes(mux, r)
	h.trashRoutes(r)
	h.uploadLinkRoutes(mux, r)
	h.v1Routes(r)
}

const maxBody = 16 << 10

func (h *Handler) actor(r *http.Request) Actor {
	p, _ := auth.FromContext(r.Context())
	return Actor{UserID: p.User.ID, IP: auth.ClientIP(r, h.trustProxy), UserAgent: r.UserAgent()}
}

func optionalQuery(r *http.Request, name string) *string {
	if v := r.URL.Query().Get(name); v != "" {
		return &v
	}
	return nil
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	out, err := h.svc.List(r.Context(), h.actor(r).UserID, r.PathValue("id"), optionalQuery(r, "folderId"),
		r.URL.Query().Get("cursor"), limit)
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, out)
}

func (h *Handler) search(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.Search(r.Context(), h.actor(r).UserID, r.PathValue("id"), r.URL.Query().Get("q"))
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, out)
}

func (h *Handler) createFolder(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name     string  `json:"name"`
		Path     string  `json:"path"`
		ParentID *string `json:"parentId"`
	}
	if !httpx.Decode(w, r, &in, maxBody) {
		return
	}
	if (in.Name == "") == (in.Path == "") {
		httpx.ErrorCode(w, http.StatusBadRequest, "invalid", `Give either "name" (one folder) or "path" (e.g. "Photos/2026", created as needed).`)
		return
	}
	if in.Path != "" {
		f, created, err := h.svc.EnsureFolder(r.Context(), h.actor(r), r.PathValue("id"), in.ParentID, in.Path)
		if err != nil {
			h.fail(w, err)
			return
		}
		status := http.StatusOK
		if created > 0 {
			status = http.StatusCreated
		}
		httpx.JSON(w, status, map[string]any{"folder": f, "created": created})
		return
	}
	f, err := h.svc.CreateFolder(r.Context(), h.actor(r), r.PathValue("id"), in.ParentID, in.Name)
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, map[string]any{"folder": f})
}

func (h *Handler) importObjects(w http.ResponseWriter, r *http.Request) {
	rep, err := h.svc.Import(r.Context(), h.actor(r), r.PathValue("id"))
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, rep)
}

func (h *Handler) startUpload(w http.ResponseWriter, r *http.Request) {
	var in UploadInput
	if !httpx.Decode(w, r, &in, maxBody) {
		return
	}
	u, err := h.svc.StartUpload(r.Context(), h.actor(r), r.PathValue("id"), in)
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, map[string]any{"upload": u})
}

func (h *Handler) uploadStatus(w http.ResponseWriter, r *http.Request) {
	u, err := h.svc.UploadStatus(r.Context(), h.actor(r), r.PathValue("id"))
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"upload": u})
}

func (h *Handler) signParts(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Parts []int `json:"parts"`
	}
	if r.ContentLength != 0 && !httpx.Decode(w, r, &in, 64<<10) {
		return
	}
	u, err := h.svc.SignParts(r.Context(), h.actor(r), r.PathValue("id"), in.Parts)
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"upload": u})
}

func (h *Handler) completeUpload(w http.ResponseWriter, r *http.Request) {
	f, err := h.svc.CompleteUpload(r.Context(), h.actor(r), r.PathValue("id"))
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"file": f})
}

func (h *Handler) abortUpload(w http.ResponseWriter, r *http.Request) {
	if err := h.svc.AbortUpload(r.Context(), h.actor(r), r.PathValue("id")); err != nil {
		h.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) getFile(w http.ResponseWriter, r *http.Request) {
	f, err := h.svc.GetFile(r.Context(), h.actor(r).UserID, r.PathValue("id"))
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"file": f})
}

func (h *Handler) updateFile(w http.ResponseWriter, r *http.Request) {
	var p FilePatch
	if !httpx.Decode(w, r, &p, maxBody) {
		return
	}
	f, err := h.svc.UpdateFile(r.Context(), h.actor(r), r.PathValue("id"), p)
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"file": f})
}

// deleteFile moves the file to the trash; ?permanent=1 deletes it for good.
func (h *Handler) deleteFile(w http.ResponseWriter, r *http.Request) {
	res, err := h.svc.DeleteFile(r.Context(), h.actor(r), r.PathValue("id"), r.URL.Query().Get("permanent") == "1")
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, res)
}

// download returns a presigned URL, or redirects to it with ?redirect=1 so a
// plain link or <img src> works.
func (h *Handler) download(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	d, err := h.svc.DownloadURL(r.Context(), h.actor(r), r.PathValue("id"), q.Get("inline") == "1")
	if err != nil {
		h.fail(w, err)
		return
	}
	if q.Get("redirect") == "1" {
		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, d.URL, http.StatusFound)
		return
	}
	httpx.JSON(w, http.StatusOK, d)
}

func (h *Handler) getFolder(w http.ResponseWriter, r *http.Request) {
	f, err := h.svc.GetFolder(r.Context(), h.actor(r).UserID, r.PathValue("id"))
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"folder": f})
}

func (h *Handler) updateFolder(w http.ResponseWriter, r *http.Request) {
	var p FolderPatch
	if !httpx.Decode(w, r, &p, maxBody) {
		return
	}
	f, err := h.svc.UpdateFolder(r.Context(), h.actor(r), r.PathValue("id"), p)
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"folder": f})
}

func (h *Handler) deleteFolder(w http.ResponseWriter, r *http.Request) {
	res, err := h.svc.DeleteFolder(r.Context(), h.actor(r), r.PathValue("id"), r.URL.Query().Get("permanent") == "1")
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

func (h *Handler) zip(w http.ResponseWriter, r *http.Request) {
	// A big folder takes longer than any fixed write timeout.
	_ = http.NewResponseController(w).SetWriteDeadline(timeZero)
	started := false
	err := h.svc.WriteZip(r.Context(), h.actor(r), r.PathValue("id"), func(name string) io.Writer {
		started = true
		hd := w.Header()
		hd.Set("Content-Type", "application/zip")
		hd.Set("Content-Disposition", s3x.ContentDisposition("attachment", name))
		hd.Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		return w
	})
	if err != nil {
		if !started {
			h.fail(w, err)
			return
		}
		h.log.Warn("zip download ended early", "folder", r.PathValue("id"), "err", err)
	}
}

func (h *Handler) fail(w http.ResponseWriter, err error) {
	var ve *ValidationError
	var nt *NameTakenError
	var ie *IncompleteError
	var se *s3x.Error
	var tooLarge *TooLargeError
	switch {
	case errors.As(err, &ve):
		httpx.ErrorCode(w, http.StatusBadRequest, "invalid", ve.Msg)
	case errors.As(err, &nt):
		httpx.JSON(w, http.StatusConflict, map[string]string{"error": "A " + nt.Kind + " with that name already exists here.",
			"code": "name_taken", "existingId": nt.ExistingID})
	case errors.Is(err, ErrBusy):
		httpx.ErrorCode(w, http.StatusConflict, "busy", "Another upload to this path is in progress. Try again when it finishes.")
	case errors.As(err, &ie):
		httpx.JSON(w, http.StatusConflict, map[string]any{"error": ie.Error(), "code": "upload_incomplete", "missingParts": ie.Missing})
	case errors.Is(err, ErrLinkFull):
		httpx.ErrorCode(w, http.StatusForbidden, "limit_reached", "This link has received all the files it accepts.")
	case errors.As(err, &tooLarge):
		httpx.ErrorCode(w, http.StatusRequestEntityTooLarge, "too_large", tooLarge.Error())
	case errors.Is(err, ErrExpired):
		httpx.ErrorCode(w, http.StatusGone, "expired", "This link has expired.")
	case errors.Is(err, ErrNotFound):
		httpx.ErrorCode(w, http.StatusNotFound, "not_found", "Not found")
	case errors.Is(err, ErrForbidden):
		httpx.ErrorCode(w, http.StatusForbidden, "forbidden", "Your access to this bucket doesn't allow that.")
	case errors.As(err, &se):
		// The provider failed, not the request.
		httpx.ErrorCode(w, http.StatusBadGateway, se.Code, se.Message)
	default:
		h.log.Error("files request failed", "err", err)
		httpx.Error(w, http.StatusInternalServerError, "Something went wrong")
	}
}
