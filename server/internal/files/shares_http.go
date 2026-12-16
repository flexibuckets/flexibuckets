package files

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/flexibuckets/flexibuckets/server/internal/auth"
	"github.com/flexibuckets/flexibuckets/server/internal/httpx"
	"github.com/flexibuckets/flexibuckets/server/internal/s3x"
)

func (h *Handler) shareRoutes(mux *http.ServeMux, r func(string, http.HandlerFunc)) {
	for _, kind := range []string{KindFile, KindFolder} {
		base := "/api/v2/" + kind + "s/{id}/share"
		r("GET "+base, h.getShare(kind))
		r("PUT "+base, h.putShare(kind))
		r("DELETE "+base, h.deleteShare(kind))
	}
	r("GET /api/v2/shares", h.listShares)

	// Public: anyone with the token.
	mux.HandleFunc("GET /api/v2/public/shares/{token}", h.publicOpen)
	mux.HandleFunc("GET /api/v2/public/shares/{token}/items", h.publicItems)
	mux.HandleFunc("GET /api/v2/public/shares/{token}/download", h.publicDownload)
	mux.HandleFunc("GET /api/v2/public/shares/{token}/zip", h.publicZip)

	// v1 paths.
	mux.HandleFunc("GET /api/download/{token}", h.v1PublicDownload)
	mux.HandleFunc("GET /api/v1/shared/{token}", h.v1SharedInfo)
	r("POST /api/v1/files/{id}/share", h.v1Share(KindFile))
	r("POST /api/v1/folders/{id}/share", h.v1Share(KindFolder))
}

func (h *Handler) getShare(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s, err := h.svc.GetShare(r.Context(), h.actor(r).UserID, kind, r.PathValue("id"))
		if err != nil {
			h.fail(w, err)
			return
		}
		httpx.JSON(w, http.StatusOK, map[string]any{"share": s})
	}
}

func (h *Handler) putShare(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in ShareInput
		if r.ContentLength != 0 && !httpx.Decode(w, r, &in, maxBody) {
			return
		}
		s, err := h.svc.Share(r.Context(), h.actor(r), kind, r.PathValue("id"), in)
		if err != nil {
			h.fail(w, err)
			return
		}
		httpx.JSON(w, http.StatusOK, map[string]any{"share": s})
	}
}

func (h *Handler) deleteShare(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := h.svc.Unshare(r.Context(), h.actor(r), kind, r.PathValue("id")); err != nil {
			h.fail(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func (h *Handler) listShares(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.ListShares(r.Context(), h.actor(r).UserID)
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"shares": out})
}

// ---- public ----

// guard rate-limits token lookups per IP: v1 tokens are only 6 characters,
// so unlimited misses would let someone walk the token space.
func (h *Handler) guard(w http.ResponseWriter, r *http.Request) (ip string, ok bool) {
	ip = auth.ClientIP(r, h.trustProxy)
	if !h.misses.Allow(ip) {
		w.Header().Set("Retry-After", "600")
		httpx.ErrorCode(w, http.StatusTooManyRequests, "rate_limited", "Too many unknown links from your address. Try again later.")
		return ip, false
	}
	return ip, true
}

// publicFail is fail plus counting misses toward the rate limit.
func (h *Handler) publicFail(w http.ResponseWriter, ip string, err error) {
	if errors.Is(err, ErrNotFound) {
		h.misses.Fail(ip)
		httpx.ErrorCode(w, http.StatusNotFound, "not_found", "This link doesn't exist or was turned off.")
		return
	}
	if errors.Is(err, ErrExpired) {
		httpx.ErrorCode(w, http.StatusGone, "expired", "This link has expired.")
		return
	}
	h.fail(w, err)
}

// noIndex keeps shared pages and files out of search engines and caches.
func noIndex(w http.ResponseWriter) {
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	w.Header().Set("Referrer-Policy", "no-referrer")
}

func (h *Handler) publicOpen(w http.ResponseWriter, r *http.Request) {
	ip, ok := h.guard(w, r)
	if !ok {
		return
	}
	noIndex(w)
	s, err := h.svc.OpenShare(r.Context(), r.PathValue("token"))
	if err != nil {
		h.publicFail(w, ip, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"share": s})
}

func (h *Handler) publicItems(w http.ResponseWriter, r *http.Request) {
	ip, ok := h.guard(w, r)
	if !ok {
		return
	}
	noIndex(w)
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	l, err := h.svc.BrowseShare(r.Context(), r.PathValue("token"), optionalQuery(r, "folderId"), r.URL.Query().Get("cursor"), limit)
	if err != nil {
		h.publicFail(w, ip, err)
		return
	}
	httpx.JSON(w, http.StatusOK, l)
}

func (h *Handler) publicDownload(w http.ResponseWriter, r *http.Request) {
	ip, ok := h.guard(w, r)
	if !ok {
		return
	}
	noIndex(w)
	q := r.URL.Query()
	d, err := h.svc.ShareDownload(r.Context(), r.PathValue("token"), q.Get("fileId"), q.Get("inline") == "1", ip)
	if err != nil {
		h.publicFail(w, ip, err)
		return
	}
	if q.Get("redirect") == "1" {
		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, d.URL, http.StatusFound)
		return
	}
	httpx.JSON(w, http.StatusOK, d)
}

func (h *Handler) publicZip(w http.ResponseWriter, r *http.Request) {
	ip, ok := h.guard(w, r)
	if !ok {
		return
	}
	noIndex(w)
	_ = http.NewResponseController(w).SetWriteDeadline(timeZero)
	started := false
	err := h.svc.ShareZip(r.Context(), r.PathValue("token"), optionalQuery(r, "folderId"), ip, func(name string) io.Writer {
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
			h.publicFail(w, ip, err)
			return
		}
		h.log.Warn("shared zip ended early", "err", err)
	}
}

// ---- v1 ----

// v1PublicDownload is v1's /api/download/<token>. v1 streamed the file
// through the server; v2 redirects to S3 so the bytes skip the server.
func (h *Handler) v1PublicDownload(w http.ResponseWriter, r *http.Request) {
	ip, ok := h.guard(w, r)
	if !ok {
		return
	}
	noIndex(w)
	d, err := h.svc.ShareDownload(r.Context(), r.PathValue("token"), "", false, ip)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			h.misses.Fail(ip)
			httpx.Error(w, http.StatusNotFound, "File not found")
			return
		}
		if errors.Is(err, ErrExpired) {
			httpx.Error(w, http.StatusGone, "Share link has expired")
			return
		}
		h.fail(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, d.URL, http.StatusFound)
}

func v1ShareRow(r ShareRow) map[string]any {
	m := map[string]any{
		"id": r.ID, "sharedById": r.SharedByID, "teamId": r.TeamID, "downloadUrl": r.Token,
		"expiresAt": r.ExpiresAt, "isSharedInfinitely": r.Infinite, "createdAt": r.CreatedAt, "updatedAt": r.UpdatedAt,
	}
	if r.Kind == KindFile {
		m["fileId"] = r.ItemID
		m["downloadedSize"] = fmt.Sprint(r.Downloaded)
	} else {
		m["folderId"] = r.ItemID
	}
	return m
}

// v1SharedInfo is v1's public GET /api/v1/shared/<token>: the SharedFile row
// with its file. v1 answered 200 with null for unknown or expired links;
// v2 answers 404.
func (h *Handler) v1SharedInfo(w http.ResponseWriter, r *http.Request) {
	ip, ok := h.guard(w, r)
	if !ok {
		return
	}
	noIndex(w)
	ctx := r.Context()
	row, err := h.svc.open(ctx, r.PathValue("token"))
	if err == nil && row.Kind != KindFile {
		err = ErrNotFound
	}
	if err != nil {
		if errors.Is(err, ErrNotFound) || errors.Is(err, ErrExpired) {
			if errors.Is(err, ErrNotFound) {
				h.misses.Fail(ip)
			}
			httpx.Error(w, http.StatusNotFound, "Shared resource not found or expired")
			return
		}
		h.fail(w, err)
		return
	}
	f, err := h.svc.store.GetFile(ctx, row.ItemID)
	if err != nil {
		h.fail(w, err)
		return
	}
	out := v1ShareRow(row)
	out["file"] = map[string]any{
		"id": f.ID, "name": f.Name, "type": f.Type, "size": fmt.Sprint(f.Size), "s3Key": f.Key, "userId": f.UserID,
		"folderId": f.FolderID, "s3CredentialId": f.BucketID, "isShared": true, "shortUrl": nil,
		"createdAt": f.CreatedAt, "updatedAt": f.UpdatedAt,
	}
	httpx.JSON(w, http.StatusOK, out)
}

// v1Share is v1's POST /api/v1/{files,folders}/<id>/share with
// {expiresInHours (default 168), isInfinite}. "Infinite" really meant 7
// days kept alive by a refresh job in v1; in v2 it means no expiry.
func (h *Handler) v1Share(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			ExpiresInHours float64 `json:"expiresInHours"`
			IsInfinite     bool    `json:"isInfinite"`
		}
		if r.ContentLength != 0 && !httpx.Decode(w, r, &in, maxBody) {
			return
		}
		if in.ExpiresInHours <= 0 {
			in.ExpiresInHours = 168
		}
		opt := OptionalTime{Set: true}
		if !in.IsInfinite {
			t := h.svc.now().Add(time.Duration(in.ExpiresInHours * float64(time.Hour)))
			opt.Value = &t
		}
		ctx := r.Context()
		if _, err := h.svc.Share(ctx, h.actor(r), kind, r.PathValue("id"), ShareInput{ExpiresAt: opt}); err != nil {
			if errors.Is(err, ErrNotFound) {
				httpx.Error(w, http.StatusNotFound, map[string]string{KindFile: "File", KindFolder: "Folder"}[kind]+" not found")
				return
			}
			h.fail(w, err)
			return
		}
		row, err := h.svc.store.GetShare(ctx, kind, r.PathValue("id"))
		if err != nil {
			h.fail(w, err)
			return
		}
		httpx.JSON(w, http.StatusOK, v1ShareRow(row))
	}
}
