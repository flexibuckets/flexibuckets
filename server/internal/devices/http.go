// Package devices implements pairing and the narrowly scoped desktop backup API.
// Device tokens are accepted only by /api/v2/device/*.
package devices

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"path"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/flexibuckets/flexibuckets/server/internal/audit"
	"github.com/flexibuckets/flexibuckets/server/internal/auth"
	"github.com/flexibuckets/flexibuckets/server/internal/buckets"
	"github.com/flexibuckets/flexibuckets/server/internal/files"
	"github.com/flexibuckets/flexibuckets/server/internal/httpx"
	"github.com/flexibuckets/flexibuckets/server/internal/ids"
	"github.com/flexibuckets/flexibuckets/server/internal/ratelimit"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Handler struct {
	db         *pgxpool.Pool
	buckets    *buckets.Service
	files      *files.Service
	audit      audit.Logger
	log        *slog.Logger
	trustProxy bool
	limiter    *ratelimit.Limiter
	progress   *progressStore
	publicURL  func() string
}

func NewHandler(db *pgxpool.Pool, b *buckets.Service, f *files.Service, a audit.Logger, l *slog.Logger, trust bool) *Handler {
	return &Handler{db: db, buckets: b, files: f, audit: a, log: l, trustProxy: trust, limiter: ratelimit.New(20, 10*time.Minute, nil), progress: newProgressStore(nil)}
}

// WithPublicURL sets where the server says it can be reached. Pairing codes
// carry it so a phone scanning the QR code is sent to the public address, not
// to whatever address the browser that generated the code used.
func (h *Handler) WithPublicURL(fn func() string) *Handler {
	h.publicURL = fn
	return h
}

func (h *Handler) Routes(m *http.ServeMux, session func(http.Handler) http.Handler) {
	m.Handle("POST /api/v2/devices/pairings", session(http.HandlerFunc(h.pairing)))
	m.Handle("GET /api/v2/devices", session(http.HandlerFunc(h.list)))
	m.Handle("DELETE /api/v2/devices/{id}", session(http.HandlerFunc(h.revoke)))
	m.Handle("PATCH /api/v2/devices/{id}", session(http.HandlerFunc(h.setScope)))
	m.Handle("GET /api/v2/devices/policies", session(http.HandlerFunc(h.policies)))
	m.Handle("PUT /api/v2/devices/policies/{id}", session(http.HandlerFunc(h.setPolicy)))
	m.Handle("PATCH /api/v2/devices/{id}/read", session(http.HandlerFunc(h.setRead)))
	m.HandleFunc("POST /api/v2/device/pair", h.pair)
	m.HandleFunc("GET /api/v2/device/me", h.device(h.me))
	m.HandleFunc("DELETE /api/v2/device/me", h.device(h.forget))
	m.HandleFunc("GET /api/v2/device/buckets", h.device(h.deviceBuckets))
	m.HandleFunc("POST /api/v2/device/uploads", h.device(h.start))
	// A separate route lets older servers fail closed instead of replacing a file.
	m.HandleFunc("POST /api/v2/device/uploads/copy", h.device(h.startCopy))
	m.HandleFunc("GET /api/v2/device/uploads/{id}", h.device(h.status))
	m.HandleFunc("POST /api/v2/device/uploads/{id}/sign", h.device(h.sign))
	m.HandleFunc("POST /api/v2/device/uploads/{id}/complete", h.device(h.complete))
	m.HandleFunc("DELETE /api/v2/device/uploads/{id}", h.device(h.abort))
	m.HandleFunc("PUT /api/v2/device/progress", h.device(h.reportProgress))
	m.HandleFunc("GET /api/v2/device/browse/buckets", h.reader(h.browseBuckets))
	m.HandleFunc("GET /api/v2/device/browse/buckets/{id}", h.reader(h.browseList))
	m.HandleFunc("POST /api/v2/device/browse/files/{id}/download", h.reader(h.browseDownload))
	m.HandleFunc("POST /api/v2/device/browse/files/{id}/preview", h.reader(h.browsePreview))
}

func randomToken(prefix string, n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return prefix + base64.RawURLEncoding.EncodeToString(b)
}
func hash(s string) string { b := sha256.Sum256([]byte(s)); return hex.EncodeToString(b[:]) }

func (h *Handler) fail(w http.ResponseWriter, err error) {
	h.log.Error("device request failed", "err", err)
	httpx.Error(w, http.StatusInternalServerError, "Device request failed")
}
func (h *Handler) auditAction(r *http.Request, user, action, id, name string) {
	h.audit.Log(r.Context(), audit.Entry{UserID: user, Action: action, ResourceType: "device", ResourceID: id,
		ResourceName: name, IP: auth.ClientIP(r, h.trustProxy), UserAgent: r.UserAgent()})
}
func sessionUser(r *http.Request) string { p, _ := auth.FromContext(r.Context()); return p.User.ID }

func (h *Handler) pairing(w http.ResponseWriter, r *http.Request) {
	// canRead is optional: older web clients send no body, which keeps the device upload-only.
	var in struct {
		CanRead bool `json:"canRead"`
	}
	if r.ContentLength != 0 && !httpx.Decode(w, r, &in, 1024) {
		return
	}
	code := randomToken("", 18)
	expires := time.Now().Add(10 * time.Minute).UTC()
	_, err := h.db.Exec(r.Context(), `DELETE FROM fb_device_pairings WHERE expires_at < now()`)
	if err == nil {
		_, err = h.db.Exec(r.Context(), `INSERT INTO fb_device_pairings(code_hash,user_id,expires_at,can_read) VALUES ($1,$2,$3,$4)`, hash(code), sessionUser(r), expires, in.CanRead)
	}
	if err != nil {
		h.fail(w, err)
		return
	}
	out := map[string]any{"code": code, "expiresAt": expires}
	if h.publicURL != nil {
		if u := h.publicURL(); u != "" {
			out["server"] = u
		}
	}
	httpx.JSON(w, http.StatusCreated, out)
}

func (h *Handler) pair(w http.ResponseWriter, r *http.Request) {
	ip := auth.ClientIP(r, h.trustProxy)
	if !h.limiter.Allow(ip) {
		httpx.Error(w, http.StatusTooManyRequests, "Too many pairing attempts")
		return
	}
	h.limiter.Fail(ip)
	var in struct {
		Code     string `json:"code"`
		Name     string `json:"name"`
		Platform string `json:"platform"`
	}
	if !httpx.Decode(w, r, &in, 4096) {
		return
	}
	in.Name, in.Platform = strings.TrimSpace(in.Name), strings.TrimSpace(in.Platform)
	if in.Name == "" || utf8.RuneCountInString(in.Name) > 100 || in.Platform == "" || len(in.Platform) > 32 {
		httpx.Error(w, http.StatusBadRequest, "Enter a device name and platform")
		return
	}
	tx, err := h.db.Begin(r.Context())
	if err != nil {
		h.fail(w, err)
		return
	}
	defer tx.Rollback(context.WithoutCancel(r.Context()))
	var user string
	var canRead bool
	err = tx.QueryRow(r.Context(), `DELETE FROM fb_device_pairings WHERE code_hash=$1 AND expires_at>now() RETURNING user_id,can_read`, hash(in.Code)).Scan(&user, &canRead)
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.Error(w, http.StatusBadRequest, "Pairing code is invalid or expired")
		return
	}
	if err != nil {
		h.fail(w, err)
		return
	}
	id, token := ids.New(), randomToken("fbdev_", 32)
	_, err = tx.Exec(r.Context(), `INSERT INTO fb_devices(id,user_id,name,platform,token_hash,can_read) VALUES ($1,$2,$3,$4,$5,$6)`, id, user, in.Name, in.Platform, hash(token), canRead)
	if err == nil {
		err = tx.Commit(r.Context())
	}
	if err != nil {
		h.fail(w, err)
		return
	}
	h.auditAction(r, user, "DEVICE_PAIRED", id, in.Name)
	if canRead {
		h.auditAction(r, user, "DEVICE_READ_GRANT", id, in.Name)
	}
	httpx.JSON(w, http.StatusCreated, map[string]string{"id": id, "token": token, "userId": user})
}

type Device struct {
	ID        string     `json:"id"`
	UserID    string     `json:"userId"`
	UserEmail string     `json:"userEmail,omitempty"`
	Name      string     `json:"name"`
	Platform  string     `json:"platform"`
	CreatedAt time.Time  `json:"createdAt"`
	LastSeen  *time.Time `json:"lastSeen"`
	RevokedAt *time.Time `json:"revokedAt"`
	Scope     []Scope    `json:"scope"`
	Progress  *Progress  `json:"progress"`
	CanRead   bool       `json:"canRead"`
}

// A nil scope permits the user's writable buckets. An empty scope denies all.
type Scope struct {
	BucketID string   `json:"bucketId"`
	Prefixes []string `json:"prefixes"`
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	rows, err := h.db.Query(r.Context(), `SELECT d.id,d.user_id,d.name,d.platform,d.created_at,d.last_seen_at,d.revoked_at,d.scope,u.email,d.can_read
		FROM fb_devices d JOIN "User" u ON u.id=d.user_id WHERE d.user_id=$1 OR $2 ORDER BY d.created_at DESC`, p.User.ID, p.User.IsAdmin)
	if err != nil {
		h.fail(w, err)
		return
	}
	defer rows.Close()
	out := []Device{}
	for rows.Next() {
		var d Device
		if err := rows.Scan(&d.ID, &d.UserID, &d.Name, &d.Platform, &d.CreatedAt, &d.LastSeen, &d.RevokedAt, &d.Scope, &d.UserEmail, &d.CanRead); err != nil {
			h.fail(w, err)
			return
		}
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		h.fail(w, err)
		return
	}
	attachProgress(h.progress, out, p.User.ID)
	httpx.JSON(w, http.StatusOK, map[string]any{"devices": out})
}
func (h *Handler) setScope(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	if !p.User.IsAdmin {
		httpx.Error(w, 403, "Instance admin access required")
		return
	}
	var in struct {
		Scope []Scope `json:"scope"`
	}
	if !httpx.Decode(w, r, &in, 64<<10) {
		return
	}
	if len(in.Scope) > 100 {
		httpx.Error(w, 400, "Too many buckets")
		return
	}
	var owner string
	err := h.db.QueryRow(r.Context(), `SELECT user_id FROM fb_devices WHERE id=$1 AND revoked_at IS NULL`, r.PathValue("id")).Scan(&owner)
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.Error(w, 404, "Device not found")
		return
	}
	if err != nil {
		h.fail(w, err)
		return
	}
	seen := map[string]bool{}
	for _, s := range in.Scope {
		if s.BucketID == "" || seen[s.BucketID] || len(s.Prefixes) > 100 {
			httpx.Error(w, 400, "Invalid bucket scope")
			return
		}
		seen[s.BucketID] = true
		for _, prefix := range s.Prefixes {
			if !validPath(prefix, true) {
				httpx.Error(w, 400, "Invalid folder prefix")
				return
			}
		}
		if _, _, err = h.buckets.Conn(r.Context(), owner, s.BucketID, buckets.ReadWrite); err != nil {
			httpx.Error(w, 400, "Device owner cannot write to this bucket")
			return
		}
	}
	var value any
	if in.Scope != nil {
		b, err := json.Marshal(in.Scope)
		if err != nil {
			h.fail(w, err)
			return
		}
		value = string(b)
	}
	_, err = h.db.Exec(r.Context(), `UPDATE fb_devices SET scope=$2::jsonb WHERE id=$1`, r.PathValue("id"), value)
	if err != nil {
		h.fail(w, err)
		return
	}
	h.auditAction(r, p.User.ID, "DEVICE_POLICY_UPDATE", r.PathValue("id"), "Device scope")
	w.WriteHeader(204)
}

// Only the device's owner may change what it can read, so admins get 404 too.
func (h *Handler) setRead(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	var in struct {
		CanRead *bool `json:"canRead"`
	}
	if !httpx.Decode(w, r, &in, 1024) {
		return
	}
	if in.CanRead == nil {
		httpx.Error(w, http.StatusBadRequest, "canRead is required")
		return
	}
	var name string
	err := h.db.QueryRow(r.Context(), `UPDATE fb_devices SET can_read=$3 WHERE id=$1 AND user_id=$2 AND revoked_at IS NULL RETURNING name`,
		r.PathValue("id"), p.User.ID, *in.CanRead).Scan(&name)
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.Error(w, http.StatusNotFound, "Device not found")
		return
	}
	if err != nil {
		h.fail(w, err)
		return
	}
	action := "DEVICE_READ_REVOKE"
	if *in.CanRead {
		action = "DEVICE_READ_GRANT"
	}
	h.auditAction(r, p.User.ID, action, r.PathValue("id"), name)
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) me(w http.ResponseWriter, r *http.Request, d Device) {
	var email string
	if err := h.db.QueryRow(r.Context(), `SELECT email FROM "User" WHERE id=$1`, d.UserID).Scan(&email); err != nil {
		h.fail(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"id": d.ID, "name": d.Name, "platform": d.Platform, "canRead": d.CanRead, "userEmail": email})
}

// forget lets a device disconnect itself.
func (h *Handler) forget(w http.ResponseWriter, r *http.Request, d Device) {
	if _, err := h.db.Exec(r.Context(), `UPDATE fb_devices SET revoked_at=COALESCE(revoked_at,now()) WHERE id=$1`, d.ID); err != nil {
		h.fail(w, err)
		return
	}
	h.progress.delete(d.ID)
	h.auditAction(r, d.UserID, "DEVICE_REVOKED", d.ID, d.Name)
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) revoke(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	var name, owner string
	err := h.db.QueryRow(r.Context(), `UPDATE fb_devices SET revoked_at=COALESCE(revoked_at,now())
		WHERE id=$1 AND (user_id=$2 OR $3) RETURNING name,user_id`, r.PathValue("id"), p.User.ID, p.User.IsAdmin).Scan(&name, &owner)
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.Error(w, http.StatusNotFound, "Device not found")
		return
	}
	if err != nil {
		h.fail(w, err)
		return
	}
	h.progress.delete(r.PathValue("id"))
	h.auditAction(r, p.User.ID, "DEVICE_REVOKED", r.PathValue("id"), name)
	w.WriteHeader(http.StatusNoContent)
}

type policy struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Prefixes []string `json:"prefixes"`
}

// A personal bucket's owner, an instance admin, or the admin of the team
// it is shared with can manage its policy. Members cannot widen team policy.
func (h *Handler) policies(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	rows, err := h.db.Query(r.Context(), `SELECT c."id",c."bucket",p.prefixes FROM "S3Credential" c
		LEFT JOIN fb_device_bucket_policies p ON p.bucket_id=c."id"
		WHERE (c."userId"=$1 AND NOT EXISTS (SELECT 1 FROM "TeamSharedBucket" b WHERE b."s3CredentialId"=c."id")) OR $2 OR EXISTS (
		 SELECT 1 FROM "TeamSharedBucket" b JOIN "TeamMember" m ON m."teamId"=b."teamId"
		 WHERE b."s3CredentialId"=c."id" AND m."userId"=$1 AND m."role"::text IN ('OWNER','ADMIN'))
		ORDER BY c."bucket"`, p.User.ID, p.User.IsAdmin)
	if err != nil {
		h.fail(w, err)
		return
	}
	defer rows.Close()
	out := []policy{}
	for rows.Next() {
		var v policy
		if err := rows.Scan(&v.ID, &v.Name, &v.Prefixes); err != nil {
			h.fail(w, err)
			return
		}
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		h.fail(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"policies": out})
}
func validPath(s string, allowRoot bool) bool {
	if s == "" {
		return allowRoot
	}
	if len(s) > 1024 || strings.ContainsAny(s, `\`+"\x00") || path.Clean(s) != s || strings.HasPrefix(s, "/") {
		return false
	}
	for _, part := range strings.Split(s, "/") {
		if part == "." || part == ".." || strings.TrimSpace(part) != part || part == "" {
			return false
		}
		if clean, err := files.CleanName(part); err != nil || clean != part {
			return false
		}
	}
	return true
}
func allowed(prefixes []string, key string) bool {
	if prefixes == nil {
		return true
	}
	for _, p := range prefixes {
		if p == "" || strings.HasPrefix(key, p+"/") {
			return true
		}
	}
	return false
}
func (h *Handler) setPolicy(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Prefixes []string `json:"prefixes"`
	}
	if !httpx.Decode(w, r, &in, 32<<10) {
		return
	}
	if len(in.Prefixes) > 100 {
		httpx.Error(w, 400, "At most 100 prefixes are allowed")
		return
	}
	for _, p := range in.Prefixes {
		if !validPath(p, true) {
			httpx.Error(w, 400, "Use relative folder paths without . or ..")
			return
		}
	}
	p, _ := auth.FromContext(r.Context())
	id := r.PathValue("id")
	var ok bool
	err := h.db.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM "S3Credential" c WHERE c."id"=$1
		AND ((c."userId"=$2 AND NOT EXISTS(SELECT 1 FROM "TeamSharedBucket" b WHERE b."s3CredentialId"=c."id")) OR $3 OR EXISTS(SELECT 1 FROM "TeamSharedBucket" b JOIN "TeamMember" m ON m."teamId"=b."teamId"
		WHERE b."s3CredentialId"=c."id" AND m."userId"=$2 AND m."role"::text IN ('OWNER','ADMIN'))))`, id, p.User.ID, p.User.IsAdmin).Scan(&ok)
	if err != nil {
		h.fail(w, err)
		return
	}
	if !ok {
		httpx.Error(w, 404, "Bucket not found")
		return
	}
	if in.Prefixes == nil {
		_, err = h.db.Exec(r.Context(), `DELETE FROM fb_device_bucket_policies WHERE bucket_id=$1`, id)
	} else {
		_, err = h.db.Exec(r.Context(), `INSERT INTO fb_device_bucket_policies(bucket_id,prefixes) VALUES ($1,$2)
			ON CONFLICT(bucket_id) DO UPDATE SET prefixes=excluded.prefixes`, id, in.Prefixes)
	}
	if err != nil {
		h.fail(w, err)
		return
	}
	h.auditAction(r, p.User.ID, "DEVICE_POLICY_UPDATE", id, "Bucket write policy")
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) prefixes(ctx context.Context, bucket string) ([]string, error) {
	var p []string
	err := h.db.QueryRow(ctx, `SELECT prefixes FROM fb_device_bucket_policies WHERE bucket_id=$1`, bucket).Scan(&p)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return p, err
}
func (h *Handler) device(next func(http.ResponseWriter, *http.Request, Device)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		scheme, token, ok := strings.Cut(r.Header.Get("Authorization"), " ")
		if !ok || !strings.EqualFold(scheme, "Bearer") || !strings.HasPrefix(token, "fbdev_") {
			httpx.Error(w, 401, "Device token required")
			return
		}
		var d Device
		err := h.db.QueryRow(r.Context(), `UPDATE fb_devices SET last_seen_at=now() WHERE token_hash=$1 AND revoked_at IS NULL
			RETURNING id,user_id,name,platform,created_at,last_seen_at,revoked_at,scope,can_read`, hash(token)).
			Scan(&d.ID, &d.UserID, &d.Name, &d.Platform, &d.CreatedAt, &d.LastSeen, &d.RevokedAt, &d.Scope, &d.CanRead)
		if errors.Is(err, pgx.ErrNoRows) {
			httpx.Error(w, 401, "Device token is invalid or revoked")
			return
		}
		if err != nil {
			h.fail(w, err)
			return
		}
		next(w, r, d)
	}
}
func (h *Handler) deviceBuckets(w http.ResponseWriter, r *http.Request, d Device) {
	bs, err := h.buckets.List(r.Context(), d.UserID)
	if err != nil {
		h.fail(w, err)
		return
	}
	out := []map[string]any{}
	for _, b := range bs {
		if b.Access.Permission != buckets.ReadWrite && b.Access.Permission != buckets.FullAccess {
			continue
		}
		p, err := h.prefixes(r.Context(), b.ID)
		if err != nil {
			h.fail(w, err)
			return
		}
		scope, ok := bucketScope(d.Scope, b.ID)
		if !ok {
			continue
		}
		out = append(out, map[string]any{"id": b.ID, "name": b.Name, "prefixes": intersect(p, scope)})
	}
	httpx.JSON(w, 200, map[string]any{"buckets": out})
}
func (h *Handler) writable(w http.ResponseWriter, r *http.Request, d Device, bucket, key string) bool {
	scope, ok := bucketScope(d.Scope, bucket)
	if !ok || !allowed(scope, key) {
		httpx.Error(w, 403, "Path is outside the device scope")
		return false
	}
	_, _, err := h.buckets.Conn(r.Context(), d.UserID, bucket, buckets.ReadWrite)
	if err != nil {
		httpx.Error(w, 403, "Bucket write access required")
		return false
	}
	p, err := h.prefixes(r.Context(), bucket)
	if err != nil {
		h.fail(w, err)
		return false
	}
	if !allowed(p, key) {
		httpx.Error(w, 403, "Path is outside the approved folders")
		return false
	}
	return true
}
func bucketScope(scope []Scope, bucket string) ([]string, bool) {
	if scope == nil {
		return nil, true
	}
	for _, s := range scope {
		if s.BucketID == bucket {
			return s.Prefixes, true
		}
	}
	return nil, false
}
func intersect(a, b []string) []string {
	if a == nil {
		return b
	}
	if b == nil {
		return a
	}
	out := []string{}
	for _, x := range a {
		for _, y := range b {
			switch {
			case x == "" || x == y || strings.HasPrefix(y, x+"/"):
				out = append(out, y)
			case y == "" || strings.HasPrefix(x, y+"/"):
				out = append(out, x)
			}
		}
	}
	return out
}
func (h *Handler) deviceActor(r *http.Request, d Device) files.Actor {
	return files.Actor{UserID: d.UserID, IP: auth.ClientIP(r, h.trustProxy), UserAgent: "FlexiBuckets " + d.Platform + " device " + d.ID}
}
func (h *Handler) start(w http.ResponseWriter, r *http.Request, d Device) {
	h.startUpload(w, r, d, files.ConflictReplace)
}
func (h *Handler) startCopy(w http.ResponseWriter, r *http.Request, d Device) {
	h.startUpload(w, r, d, files.ConflictRename)
}
func (h *Handler) startUpload(w http.ResponseWriter, r *http.Request, d Device, conflict files.Conflict) {
	var in struct {
		BucketID string `json:"bucketId"`
		Path     string `json:"path"`
		Size     int64  `json:"size"`
		Type     string `json:"type"`
	}
	if !httpx.Decode(w, r, &in, 8192) {
		return
	}
	if !validPath(in.Path, false) {
		httpx.Error(w, 400, "Invalid relative file path")
		return
	}
	if !h.writable(w, r, d, in.BucketID, in.Path) {
		return
	}
	act := h.deviceActor(r, d)
	dir, name := path.Split(in.Path)
	var folder *string
	if dir != "" {
		f, _, err := h.files.EnsureFolder(r.Context(), act, in.BucketID, nil, strings.TrimSuffix(dir, "/"))
		if err != nil {
			h.fileError(w, err)
			return
		}
		folder = &f.ID
	}
	u, err := h.files.StartUpload(r.Context(), act, in.BucketID, files.UploadInput{
		FolderID: folder, Name: name, Size: in.Size, Type: in.Type, OnConflict: conflict,
		UniqueKey: conflict == files.ConflictRename,
	})
	if err != nil {
		h.fileError(w, err)
		return
	}
	// Replacements can retain an older object key after a web rename or move.
	if !h.writable(w, r, d, in.BucketID, u.Key) {
		_ = h.files.AbortUpload(context.WithoutCancel(r.Context()), act, u.ID)
		return
	}
	_, err = h.db.Exec(r.Context(), `INSERT INTO fb_device_uploads(upload_id,device_id) VALUES ($1,$2)`, u.ID, d.ID)
	if err != nil {
		_ = h.files.AbortUpload(context.WithoutCancel(r.Context()), act, u.ID)
		h.fail(w, err)
		return
	}
	httpx.JSON(w, 201, map[string]any{"upload": u})
}
func (h *Handler) checked(w http.ResponseWriter, r *http.Request, d Device) (files.Upload, bool) {
	var exists bool
	err := h.db.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM fb_device_uploads WHERE upload_id=$1 AND device_id=$2)`, r.PathValue("id"), d.ID).Scan(&exists)
	if err != nil {
		h.fail(w, err)
		return files.Upload{}, false
	}
	if !exists {
		httpx.Error(w, 404, "Upload not found")
		return files.Upload{}, false
	}
	u, err := h.files.UploadInfo(r.Context(), d.UserID, r.PathValue("id"))
	if err != nil {
		h.fileError(w, err)
		return files.Upload{}, false
	}
	return u, h.writable(w, r, d, u.BucketID, u.Key)
}
func (h *Handler) status(w http.ResponseWriter, r *http.Request, d Device) {
	u, ok := h.checked(w, r, d)
	if !ok {
		return
	}
	u, err := h.files.UploadStatus(r.Context(), h.deviceActor(r, d), u.ID)
	if err != nil {
		h.fileError(w, err)
		return
	}
	httpx.JSON(w, 200, map[string]any{"upload": u})
}
func (h *Handler) sign(w http.ResponseWriter, r *http.Request, d Device) {
	u, ok := h.checked(w, r, d)
	if !ok {
		return
	}
	var in struct {
		Parts []int `json:"parts"`
	}
	if !httpx.Decode(w, r, &in, 8192) {
		return
	}
	u, err := h.files.SignParts(r.Context(), h.deviceActor(r, d), u.ID, in.Parts)
	if err != nil {
		h.fileError(w, err)
		return
	}
	httpx.JSON(w, 200, map[string]any{"upload": u})
}
func (h *Handler) complete(w http.ResponseWriter, r *http.Request, d Device) {
	u, ok := h.checked(w, r, d)
	if !ok {
		return
	}
	f, err := h.files.CompleteUpload(r.Context(), h.deviceActor(r, d), u.ID)
	if err != nil {
		h.fileError(w, err)
		return
	}
	httpx.JSON(w, 200, map[string]any{"file": f, "etag": f.ETag})
}
func (h *Handler) abort(w http.ResponseWriter, r *http.Request, d Device) {
	u, ok := h.checked(w, r, d)
	if !ok {
		return
	}
	if err := h.files.AbortUpload(r.Context(), h.deviceActor(r, d), u.ID); err != nil {
		h.fileError(w, err)
		return
	}
	w.WriteHeader(204)
}
func (h *Handler) fileError(w http.ResponseWriter, err error) {
	var ve *files.ValidationError
	var taken *files.NameTakenError
	var incomplete *files.IncompleteError
	switch {
	case errors.As(err, &ve):
		httpx.Error(w, 400, ve.Msg)
	case errors.Is(err, files.ErrNotFound):
		httpx.Error(w, 404, "Upload not found")
	case errors.Is(err, files.ErrForbidden):
		httpx.Error(w, 403, "Write access denied")
	case errors.Is(err, files.ErrBusy), errors.As(err, &taken), errors.As(err, &incomplete):
		httpx.Error(w, 409, "Upload conflicts with an existing item or is incomplete")
	default:
		h.fail(w, err)
	}
}
