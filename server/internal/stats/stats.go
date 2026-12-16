// Package stats reports storage and activity for the dashboard. Unlike
// v1, which kept running counters that drifted, everything is counted from
// the rows themselves when asked.
package stats

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/flexibuckets/flexibuckets/server/internal/auth"
	"github.com/flexibuckets/flexibuckets/server/internal/httpx"
)

// size reads v1's text size columns; anything that isn't a plain number
// counts as 0, as in the files package.
func size(col string) string {
	return `(CASE WHEN ` + col + ` ~ '^[0-9]{1,18}$' THEN ` + col + `::numeric ELSE 0 END)`
}

type Count struct {
	Files int64 `json:"files"`
	Bytes int64 `json:"bytes"`
}

type Bucket struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Files   int64  `json:"files"`
	Folders int64  `json:"folders"`
	Bytes   int64  `json:"bytes"`
	Trash   Count  `json:"trash"`
}

// User is one person's view: their own buckets in full, plus what they
// did in buckets shared with them.
type User struct {
	Buckets struct {
		Owned  int `json:"owned"`
		Shared int `json:"shared"` // through teams
	} `json:"buckets"`
	// Totals over the buckets they own.
	Files   int64 `json:"files"`
	Folders int64 `json:"folders"`
	Bytes   int64 `json:"bytes"`
	Trash   Count `json:"trash"`
	// Files they uploaded, in any bucket.
	Uploaded       Count `json:"uploaded"`
	UploadedLast30 Count `json:"uploadedLast30Days"`
	Shares         struct {
		Links           int64 `json:"links"` // live share links they made
		DownloadedBytes int64 `json:"downloadedBytes"`
	} `json:"shares"`
	UploadLinks struct {
		Links         int64 `json:"links"`
		FilesReceived int64 `json:"filesReceived"`
	} `json:"uploadLinks"`
	Teams struct {
		Member int64 `json:"member"`
		Owned  int64 `json:"owned"`
	} `json:"teams"`
	APIKeys   int64    `json:"apiKeys"`
	Webhooks  int64    `json:"webhooks"`
	PerBucket []Bucket `json:"perBucket"`
}

// Instance is the admin's view of the whole server.
type Instance struct {
	Users          int64  `json:"users"`
	Admins         int64  `json:"admins"`
	Buckets        int64  `json:"buckets"`
	Files          int64  `json:"files"`
	Folders        int64  `json:"folders"`
	Bytes          int64  `json:"bytes"`
	Trash          Count  `json:"trash"`
	UploadedLast30 Count  `json:"uploadedLast30Days"`
	Teams          int64  `json:"teams"`
	ShareLinks     int64  `json:"shareLinks"`
	UploadLinks    int64  `json:"uploadLinks"`
	Webhooks       int64  `json:"webhooks"`
	ActiveSessions int64  `json:"activeSessions"`
	DatabaseBytes  int64  `json:"databaseBytes"`
	Version        string `json:"version"`
}

type Service struct {
	pool    *pgxpool.Pool
	version string
	now     func() time.Time
}

func NewService(pool *pgxpool.Pool, version string, now func() time.Time) *Service {
	if now == nil {
		now = time.Now
	}
	return &Service{pool: pool, version: version, now: now}
}

func (s *Service) since30() time.Time { return s.now().UTC().AddDate(0, 0, -30) }

func (s *Service) User(ctx context.Context, userID string) (User, error) {
	var u User
	rows, err := s.pool.Query(ctx, `SELECT c."id", c."bucket",
			COALESCE(f.live, 0), COALESCE(f.live_bytes, 0), COALESCE(d.live, 0), COALESCE(f.trashed, 0), COALESCE(f.trashed_bytes, 0)
		FROM "S3Credential" c
		LEFT JOIN LATERAL (
			SELECT count(*) FILTER (WHERE "trashedAt" IS NULL) AS live,
				COALESCE(sum(`+size(`"size"`)+`) FILTER (WHERE "trashedAt" IS NULL), 0)::bigint AS live_bytes,
				count(*) FILTER (WHERE "trashedAt" IS NOT NULL) AS trashed,
				COALESCE(sum(`+size(`"size"`)+`) FILTER (WHERE "trashedAt" IS NOT NULL), 0)::bigint AS trashed_bytes
			FROM "File" WHERE "s3CredentialId" = c."id") f ON true
		LEFT JOIN LATERAL (
			SELECT count(*) FILTER (WHERE "trashedAt" IS NULL) AS live FROM "Folder" WHERE "s3CredentialId" = c."id") d ON true
		WHERE c."userId" = $1 ORDER BY c."createdAt", c."id"`, userID)
	if err != nil {
		return User{}, err
	}
	u.PerBucket, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (Bucket, error) {
		var b Bucket
		return b, r.Scan(&b.ID, &b.Name, &b.Files, &b.Bytes, &b.Folders, &b.Trash.Files, &b.Trash.Bytes)
	})
	if err != nil {
		return User{}, err
	}
	if u.PerBucket == nil {
		u.PerBucket = []Bucket{}
	}
	u.Buckets.Owned = len(u.PerBucket)
	for _, b := range u.PerBucket {
		u.Files += b.Files
		u.Folders += b.Folders
		u.Bytes += b.Bytes
		u.Trash.Files += b.Trash.Files
		u.Trash.Bytes += b.Trash.Bytes
	}
	err = s.pool.QueryRow(ctx, `SELECT
		(SELECT count(DISTINCT t."s3CredentialId") FROM "TeamSharedBucket" t
			JOIN "TeamMember" m ON m."teamId" = t."teamId" AND m."userId" = $1
			JOIN "S3Credential" c ON c."id" = t."s3CredentialId" AND c."userId" <> $1),
		(SELECT count(*) FROM "File" WHERE "userId" = $1 AND "trashedAt" IS NULL),
		(SELECT COALESCE(sum(`+size(`"size"`)+`), 0)::bigint FROM "File" WHERE "userId" = $1 AND "trashedAt" IS NULL),
		(SELECT count(*) FROM "File" WHERE "userId" = $1 AND "trashedAt" IS NULL AND "createdAt" >= $2),
		(SELECT COALESCE(sum(`+size(`"size"`)+`), 0)::bigint FROM "File" WHERE "userId" = $1 AND "trashedAt" IS NULL AND "createdAt" >= $2),
		(SELECT count(*) FROM "SharedFile" s JOIN "File" f ON f."id" = s."fileId" AND f."trashedAt" IS NULL WHERE s."sharedById" = $1)
			+ (SELECT count(*) FROM "SharedFolder" s JOIN "Folder" d ON d."id" = s."folderId" AND d."trashedAt" IS NULL WHERE s."sharedById" = $1),
		COALESCE((SELECT `+size(`"totalDownloadedSize"`)+`::bigint FROM "User" WHERE "id" = $1), 0),
		(SELECT count(*) FROM "PublicUploadLink" WHERE "userId" = $1),
		(SELECT COALESCE(sum("currentFileCount"), 0) FROM "PublicUploadLink" WHERE "userId" = $1),
		(SELECT count(*) FROM "TeamMember" WHERE "userId" = $1),
		(SELECT count(*) FROM "TeamMember" WHERE "userId" = $1 AND "role" = 'OWNER'),
		(SELECT count(*) FROM "ApiKey" WHERE "userId" = $1),
		(SELECT count(*) FROM "Webhook" WHERE "userId" = $1)`, userID, s.since30()).
		Scan(&u.Buckets.Shared, &u.Uploaded.Files, &u.Uploaded.Bytes, &u.UploadedLast30.Files, &u.UploadedLast30.Bytes,
			&u.Shares.Links, &u.Shares.DownloadedBytes, &u.UploadLinks.Links, &u.UploadLinks.FilesReceived,
			&u.Teams.Member, &u.Teams.Owned, &u.APIKeys, &u.Webhooks)
	return u, err
}

func (s *Service) Instance(ctx context.Context) (Instance, error) {
	i := Instance{Version: s.version}
	err := s.pool.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM "User"),
		(SELECT count(*) FROM "User" WHERE "isAdmin"),
		(SELECT count(*) FROM "S3Credential"),
		(SELECT count(*) FROM "File" WHERE "trashedAt" IS NULL),
		(SELECT count(*) FROM "Folder" WHERE "trashedAt" IS NULL),
		(SELECT COALESCE(sum(`+size(`"size"`)+`), 0)::bigint FROM "File" WHERE "trashedAt" IS NULL),
		(SELECT count(*) FROM "File" WHERE "trashedAt" IS NOT NULL),
		(SELECT COALESCE(sum(`+size(`"size"`)+`), 0)::bigint FROM "File" WHERE "trashedAt" IS NOT NULL),
		(SELECT count(*) FROM "File" WHERE "trashedAt" IS NULL AND "createdAt" >= $1),
		(SELECT COALESCE(sum(`+size(`"size"`)+`), 0)::bigint FROM "File" WHERE "trashedAt" IS NULL AND "createdAt" >= $1),
		(SELECT count(*) FROM "Team"),
		(SELECT count(*) FROM "SharedFile") + (SELECT count(*) FROM "SharedFolder"),
		(SELECT count(*) FROM "PublicUploadLink"),
		(SELECT count(*) FROM "Webhook"),
		(SELECT count(*) FROM auth_sessions WHERE expires_at > now()),
		pg_database_size(current_database())`, s.since30()).
		Scan(&i.Users, &i.Admins, &i.Buckets, &i.Files, &i.Folders, &i.Bytes, &i.Trash.Files, &i.Trash.Bytes,
			&i.UploadedLast30.Files, &i.UploadedLast30.Bytes, &i.Teams, &i.ShareLinks, &i.UploadLinks, &i.Webhooks,
			&i.ActiveSessions, &i.DatabaseBytes)
	return i, err
}

// ---- HTTP ----

type Handler struct {
	svc *Service
	log *slog.Logger
}

func NewHandler(svc *Service, log *slog.Logger) *Handler {
	if log == nil {
		log = slog.Default()
	}
	return &Handler{svc: svc, log: log}
}

// Routes: requireUser for your own stats, requireAdmin for the server's.
// Both only read, so API keys may call them.
func (h *Handler) Routes(mux *http.ServeMux, requireUser, requireAdmin func(http.Handler) http.Handler) {
	mux.Handle("GET /api/v2/stats", requireUser(http.HandlerFunc(h.user)))
	mux.Handle("GET /api/v2/admin/stats", requireAdmin(http.HandlerFunc(h.instance)))
}

func (h *Handler) user(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	out, err := h.svc.User(r.Context(), p.User.ID)
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"stats": out})
}

func (h *Handler) instance(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.Instance(r.Context())
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"stats": out})
}

func (h *Handler) fail(w http.ResponseWriter, err error) {
	if errors.Is(err, context.Canceled) {
		return
	}
	h.log.Error("stats", "err", err)
	httpx.Error(w, http.StatusInternalServerError, "Something went wrong")
}
