package files

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/flexibuckets/flexibuckets/server/internal/ids"
)

// UploadLink is a v1 PublicUploadLink row: anyone with the link can upload
// into one folder of a bucket, within its limits.
type UploadLink struct {
	ID         string
	UserID     string // who made it; uploads are recorded as theirs
	OwnerName  string
	BucketID   string
	BucketName string
	Folder     string // path from the bucket root, "a/b" (v1: one folder name)
	Token      string
	// MaxFileSize is per file in bytes; 0 means no limit beyond S3's. v1
	// applied it to each submission as a whole.
	MaxFileSize  int64
	MaxFileCount *int
	Count        int // files received
	Pending      int // uploads in progress
	AllowedTypes *string
	ExpiresAt    *time.Time
	Disabled     bool // v1 "isExpired"
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// ErrLinkFull: the link has received as many files as it allows.
var ErrLinkFull = errors.New("files: this link has received all the files it accepts")

const uploadLinkSelect = `SELECT l."id", l."userId", COALESCE(u."name", u."email", ''), l."s3CredentialId", c."bucket",
	l."folderName", l."token", l."maxFileSize"::bigint, l."maxFileCount", l."currentFileCount",
	(SELECT count(*) FROM fb_upload_sessions s WHERE s.public_link_id = l."id" AND s.expires_at > now()),
	l."allowedTypes", l."expiresAt", l."isExpired", l."createdAt", l."updatedAt"
	FROM "PublicUploadLink" l JOIN "S3Credential" c ON c."id" = l."s3CredentialId" LEFT JOIN "User" u ON u."id" = l."userId"`

func scanUploadLink(r pgx.Row) (UploadLink, error) {
	var l UploadLink
	err := r.Scan(&l.ID, &l.UserID, &l.OwnerName, &l.BucketID, &l.BucketName, &l.Folder, &l.Token, &l.MaxFileSize,
		&l.MaxFileCount, &l.Count, &l.Pending, &l.AllowedTypes, &l.ExpiresAt, &l.Disabled, &l.CreatedAt, &l.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return UploadLink{}, ErrNotFound
	}
	return l, err
}

func (s *pgStore) GetUploadLink(ctx context.Context, id string) (UploadLink, error) {
	return scanUploadLink(s.pool.QueryRow(ctx, uploadLinkSelect+` WHERE l."id" = $1`, id))
}

func (s *pgStore) UploadLinkByToken(ctx context.Context, token string) (UploadLink, error) {
	return scanUploadLink(s.pool.QueryRow(ctx, uploadLinkSelect+` WHERE l."token" = $1`, token))
}

func (s *pgStore) ListUploadLinks(ctx context.Context, userID string) ([]UploadLink, error) {
	rows, err := s.pool.Query(ctx, uploadLinkSelect+` WHERE l."userId" = $1 ORDER BY l."createdAt" DESC, l."id"`, userID)
	return collect(rows, err, scanUploadLink)
}

func (s *pgStore) CreateUploadLink(ctx context.Context, l UploadLink) (UploadLink, error) {
	id := ids.New()
	_, err := s.pool.Exec(ctx, `INSERT INTO "PublicUploadLink" ("id", "userId", "s3CredentialId", "folderName", "token", "maxFileSize",
			"maxFileCount", "allowedTypes", "expiresAt", "isExpired", "createdAt", "updatedAt")
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, `+utcNow+`, `+utcNow+`)`,
		id, l.UserID, l.BucketID, l.Folder, l.Token, l.MaxFileSize, l.MaxFileCount, l.AllowedTypes, l.ExpiresAt, l.Disabled)
	if isUnique(err) {
		return UploadLink{}, ErrBusy // token collision; the caller retries
	}
	if err != nil {
		return UploadLink{}, err
	}
	return s.GetUploadLink(ctx, id)
}

func (s *pgStore) UpdateUploadLink(ctx context.Context, l UploadLink) (UploadLink, error) {
	tag, err := s.pool.Exec(ctx, `UPDATE "PublicUploadLink" SET "folderName" = $2, "maxFileSize" = $3, "maxFileCount" = $4,
			"allowedTypes" = $5, "expiresAt" = $6, "isExpired" = $7, "updatedAt" = `+utcNow+`
		WHERE "id" = $1`, l.ID, l.Folder, l.MaxFileSize, l.MaxFileCount, l.AllowedTypes, l.ExpiresAt, l.Disabled)
	if err != nil {
		return UploadLink{}, err
	}
	if tag.RowsAffected() == 0 {
		return UploadLink{}, ErrNotFound
	}
	return s.GetUploadLink(ctx, l.ID)
}

func (s *pgStore) DeleteUploadLink(ctx context.Context, id string) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM "PublicUploadLink" WHERE "id" = $1`, id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// linkHasRoom locks the link and checks files received plus uploads in
// progress stay under its file limit, so parallel uploads can't overshoot.
func linkHasRoom(ctx context.Context, tx pgx.Tx, linkID string) error {
	var max *int
	var count, pending int
	err := tx.QueryRow(ctx, `SELECT "maxFileCount", "currentFileCount" FROM "PublicUploadLink" WHERE "id" = $1 FOR UPDATE`, linkID).
		Scan(&max, &count)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if max == nil {
		return nil
	}
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM fb_upload_sessions WHERE public_link_id = $1 AND expires_at > now()`, linkID).Scan(&pending); err != nil {
		return err
	}
	if count+pending >= *max {
		return ErrLinkFull
	}
	return nil
}
