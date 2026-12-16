package files

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/flexibuckets/flexibuckets/server/internal/ids"
)

// ShareRow is a v1 SharedFile or SharedFolder row: the one public link of a
// file or folder ("anyone with the link can view").
type ShareRow struct {
	ID           string
	Kind         string // "file" or "folder"
	ItemID       string
	ItemName     string
	BucketID     string
	Token        string // v1 "downloadUrl"
	SharedByID   string
	SharedByName string
	TeamID       *string
	ExpiresAt    *time.Time
	Infinite     bool // v1 isSharedInfinitely: ignore ExpiresAt
	Downloaded   int64
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// Expired reports whether the link no longer works at now.
func (r ShareRow) Expired(now time.Time) bool {
	return !r.Infinite && r.ExpiresAt != nil && !now.Before(*r.ExpiresAt)
}

const (
	KindFile   = "file"
	KindFolder = "folder"
)

var fileShareSelect = `SELECT s."id", 'file', s."fileId", f."name", f."s3CredentialId", s."downloadUrl", s."sharedById",
	COALESCE(u."name", u."email", ''), s."teamId", s."expiresAt", s."isSharedInfinitely", ` + num(`s."downloadedSize"`) + `::bigint,
	s."createdAt", s."updatedAt"
	FROM "SharedFile" s JOIN "File" f ON f."id" = s."fileId" LEFT JOIN "User" u ON u."id" = s."sharedById"`

const folderShareSelect = `SELECT s."id", 'folder', s."folderId", d."name", d."s3CredentialId", s."downloadUrl", s."sharedById",
	COALESCE(u."name", u."email", ''), s."teamId", s."expiresAt", s."isSharedInfinitely", 0::bigint,
	s."createdAt", s."updatedAt"
	FROM "SharedFolder" s JOIN "Folder" d ON d."id" = s."folderId" LEFT JOIN "User" u ON u."id" = s."sharedById"`

func scanShare(r pgx.Row) (ShareRow, error) {
	var s ShareRow
	err := r.Scan(&s.ID, &s.Kind, &s.ItemID, &s.ItemName, &s.BucketID, &s.Token, &s.SharedByID, &s.SharedByName,
		&s.TeamID, &s.ExpiresAt, &s.Infinite, &s.Downloaded, &s.CreatedAt, &s.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return ShareRow{}, ErrNotFound
	}
	return s, err
}

// shareTable returns the table, item column, item table and select for kind.
func shareTable(kind string) (table, col, itemTable, sel string) {
	if kind == KindFolder {
		return `"SharedFolder"`, `"folderId"`, `"Folder"`, folderShareSelect
	}
	return `"SharedFile"`, `"fileId"`, `"File"`, fileShareSelect
}

func getShare(ctx context.Context, q querier, kind, itemID string) (ShareRow, error) {
	_, col, _, sel := shareTable(kind)
	return scanShare(q.QueryRow(ctx, sel+` WHERE s.`+col+` = $1`, itemID))
}

func (s *pgStore) GetShare(ctx context.Context, kind, itemID string) (ShareRow, error) {
	return getShare(ctx, s.pool, kind, itemID)
}

// UpsertShare creates the link (with r.Token) or, if the item already has
// one, keeps its token and updates the expiry.
func (s *pgStore) UpsertShare(ctx context.Context, r ShareRow) (ShareRow, bool, error) {
	table, col, itemTable, _ := shareTable(r.Kind)
	var out ShareRow
	var created bool
	err := s.tx(ctx, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `INSERT INTO `+table+` ("id", `+col+`, "sharedById", "teamId", "downloadUrl", "expiresAt",
				"isSharedInfinitely", "createdAt", "updatedAt")
			VALUES ($1, $2, $3, $4, $5, $6, $7, `+utcNow+`, `+utcNow+`)
			ON CONFLICT (`+col+`) DO UPDATE SET "expiresAt" = EXCLUDED."expiresAt",
				"isSharedInfinitely" = EXCLUDED."isSharedInfinitely", "updatedAt" = `+utcNow+`
			RETURNING (xmax = 0)`,
			ids.New(), r.ItemID, r.SharedByID, r.TeamID, r.Token, r.ExpiresAt, r.ExpiresAt == nil).Scan(&created)
		if isUnique(err) {
			return ErrBusy // token collision; the caller retries with a new one
		}
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE `+itemTable+` SET "isShared" = true WHERE "id" = $1`, r.ItemID); err != nil {
			return err
		}
		out, err = getShare(ctx, tx, r.Kind, r.ItemID)
		return err
	})
	return out, created, err
}

func (s *pgStore) DeleteShare(ctx context.Context, kind, itemID string) error {
	table, col, itemTable, _ := shareTable(kind)
	return s.tx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM `+table+` WHERE `+col+` = $1`, itemID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		_, err = tx.Exec(ctx, `UPDATE `+itemTable+` SET "isShared" = false WHERE "id" = $1`, itemID)
		return err
	})
}

// ShareByToken finds a link by its token. v1's /api/share-folder stored the
// whole page URL ("https://host/shared/folder/<token>") instead of the
// token, so folder links also match on that suffix.
func (s *pgStore) ShareByToken(ctx context.Context, token string) (ShareRow, error) {
	// Links to items in the trash stop working, and work again on restore.
	r, err := scanShare(s.pool.QueryRow(ctx, fileShareSelect+` WHERE s."downloadUrl" = $1 AND f."trashedAt" IS NULL`, token))
	if !errors.Is(err, ErrNotFound) {
		return r, err
	}
	esc := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(token)
	return scanShare(s.pool.QueryRow(ctx, folderShareSelect+` WHERE (s."downloadUrl" = $1 OR s."downloadUrl" LIKE $2 ESCAPE '\')
		AND d."trashedAt" IS NULL ORDER BY s."createdAt" LIMIT 1`, token, "%/shared/folder/"+esc))
}

func (s *pgStore) ListShares(ctx context.Context, sharedByID string) ([]ShareRow, error) {
	rows, err := s.pool.Query(ctx, `(`+fileShareSelect+` WHERE s."sharedById" = $1 AND f."trashedAt" IS NULL)
		UNION ALL (`+folderShareSelect+` WHERE s."sharedById" = $1 AND d."trashedAt" IS NULL)
		ORDER BY 14 DESC`, sharedByID)
	return collect(rows, err, scanShare)
}

// CountShareDownload adds to the link's and the sharer's download totals,
// as v1 did. Folder links have no counter of their own in v1's schema.
func (s *pgStore) CountShareDownload(ctx context.Context, r ShareRow, bytes int64) error {
	if bytes <= 0 {
		return nil
	}
	if r.Kind == KindFile {
		if _, err := s.pool.Exec(ctx, `UPDATE "SharedFile" SET "downloadedSize" = (`+num(`"downloadedSize"`)+` + $2::numeric)::text
			WHERE "id" = $1`, r.ID, bytes); err != nil {
			return err
		}
	}
	_, err := s.pool.Exec(ctx, `UPDATE "User" SET "totalDownloadedSize" = (`+num(`"totalDownloadedSize"`)+` + $2::numeric)::text
		WHERE "id" = $1`, r.SharedByID, bytes)
	return err
}

// FolderInTree reports whether folderID is rootID or below it.
func (s *pgStore) FolderInTree(ctx context.Context, rootID, folderID string) (bool, error) {
	crumbs, err := path_(ctx, s.pool, folderID)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	for _, c := range crumbs {
		if c.ID == rootID {
			return true, nil
		}
	}
	return false, nil
}
