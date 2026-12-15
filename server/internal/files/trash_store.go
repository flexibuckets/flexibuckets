package files

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// TrashRow is a file or folder someone deleted, as the trash lists it.
// Items inside a deleted folder are not listed on their own: they come back
// (or go) with it.
type TrashRow struct {
	Kind          string
	ID            string
	BucketID      string
	Name          string
	ParentID      *string // where it was; may since be gone or in the trash too
	OwnerID       string  // uploader of a file, creator of a folder
	Size          int64   // bytes held in the bucket
	Files         int64
	TrashedAt     time.Time
	TrashedByID   string
	TrashedByName string
}

// TrashPage is a cursor into a trash listing, newest first.
type TrashPage struct {
	BeforeAt time.Time
	BeforeID string
	Limit    int
}

var trashFileSelect = `SELECT 'file' AS kind, f."id", f."s3CredentialId" AS bucket, f."name", f."folderId" AS parent, f."userId" AS owner,
	` + num(`f."size"`) + `::bigint AS size, 1::bigint AS files, f."trashedAt" AS trashed_at,
	COALESCE(f."trashedById", '') AS by_id, COALESCE(u."name", u."email", '') AS by_name
	FROM "File" f LEFT JOIN "User" u ON u."id" = f."trashedById"
	WHERE f."trashRootId" = f."id"`

var trashFolderSelect = `SELECT 'folder', d."id", d."s3CredentialId", d."name", d."parentId", d."userId",
	COALESCE((SELECT SUM(` + num(`x."size"`) + `) FROM "File" x WHERE x."trashRootId" = d."id"), 0)::bigint,
	(SELECT count(*) FROM "File" x WHERE x."trashRootId" = d."id"), d."trashedAt",
	COALESCE(d."trashedById", ''), COALESCE(u."name", u."email", '')
	FROM "Folder" d LEFT JOIN "User" u ON u."id" = d."trashedById"
	WHERE d."trashRootId" = d."id"`

func scanTrash(r pgx.Row) (TrashRow, error) {
	var t TrashRow
	err := r.Scan(&t.Kind, &t.ID, &t.BucketID, &t.Name, &t.ParentID, &t.OwnerID, &t.Size, &t.Files, &t.TrashedAt,
		&t.TrashedByID, &t.TrashedByName)
	if errors.Is(err, pgx.ErrNoRows) {
		return TrashRow{}, ErrNotFound
	}
	return t, err
}

func getTrashed(ctx context.Context, q querier, kind, id string) (TrashRow, error) {
	if kind == KindFolder {
		return scanTrash(q.QueryRow(ctx, trashFolderSelect+` AND d."id" = $1`, id))
	}
	return scanTrash(q.QueryRow(ctx, trashFileSelect+` AND f."id" = $1`, id))
}

func (s *pgStore) GetTrashed(ctx context.Context, kind, id string) (TrashRow, error) {
	return getTrashed(ctx, s.pool, kind, id)
}

// Trash hides a live file, or a folder with everything in it, and takes
// its bytes off the folders above it. The objects stay in the bucket and
// still count toward the uploader's storage until the item is purged.
func (s *pgStore) Trash(ctx context.Context, kind, id, byID string) (TrashRow, error) {
	var out TrashRow
	err := s.tx(ctx, func(tx pgx.Tx) error {
		var bucketID string
		var parent *string
		var size int64
		load := func() error {
			if kind == KindFolder {
				f, err := getFolder(ctx, tx, id)
				bucketID, parent, size = f.BucketID, f.ParentID, f.Size
				return err
			}
			f, err := getFile(ctx, tx, id)
			bucketID, parent, size = f.BucketID, f.FolderID, f.Size
			return err
		}
		if err := load(); err != nil {
			return err
		}
		if err := lockBucket(ctx, tx, bucketID); err != nil {
			return err
		}
		if err := load(); err != nil { // as of holding the lock
			return err
		}
		const mark = `SET "trashedAt" = ` + utcNow + `, "trashedById" = $2, "trashRootId" = $1`
		if kind == KindFolder {
			if _, err := tx.Exec(ctx, `WITH RECURSIVE sub AS (
					SELECT "id", 0 AS depth FROM "Folder" WHERE "id" = $1
					UNION ALL
					SELECT f."id", s.depth + 1 FROM "Folder" f JOIN sub s ON f."parentId" = s."id"
					WHERE s.depth < $3 AND f."trashedAt" IS NULL
				) UPDATE "Folder" `+mark+` WHERE "id" IN (SELECT "id" FROM sub)`, id, byID, maxDepth); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE "File" `+mark+` WHERE "trashedAt" IS NULL
				AND "folderId" IN (SELECT "id" FROM "Folder" WHERE "trashRootId" = $1)`, id, byID); err != nil {
				return err
			}
		} else if _, err := tx.Exec(ctx, `UPDATE "File" `+mark+` WHERE "id" = $1`, id, byID); err != nil {
			return err
		}
		if err := addToFolders(ctx, tx, parent, -size); err != nil {
			return err
		}
		var err error
		out, err = getTrashed(ctx, tx, kind, id)
		return err
	})
	return out, err
}

func (s *pgStore) ListTrash(ctx context.Context, bucketID string, byID *string, p TrashPage) ([]TrashRow, error) {
	var before *time.Time
	if !p.BeforeAt.IsZero() {
		before = &p.BeforeAt
	}
	rows, err := s.pool.Query(ctx, `SELECT * FROM (
			(`+trashFileSelect+` AND f."s3CredentialId" = $1)
			UNION ALL
			(`+trashFolderSelect+` AND d."s3CredentialId" = $1)
		) t
		WHERE ($2::text IS NULL OR t.by_id = $2)
			AND ($3::timestamp IS NULL OR (t.trashed_at, t."id") < ($3::timestamp, $4))
		ORDER BY t.trashed_at DESC, t."id" DESC LIMIT $5`, bucketID, byID, before, p.BeforeID, p.Limit)
	return collect(rows, err, scanTrash)
}

// freeName returns name, or "name (n).ext" if taken says it is in use.
func freeName(name string, taken func(string) (bool, error)) (string, error) {
	for i := 0; i < 1000; i++ {
		cand := name
		if i > 0 {
			cand = WithSuffix(name, fmt.Sprintf(" (%d)", i))
		}
		t, err := taken(cand)
		if err != nil {
			return "", err
		}
		if !t {
			return cand, nil
		}
	}
	return "", &ValidationError{Msg: "Too many items with this name in the folder."}
}

// Restore puts an item back where it was, or at the bucket root if that
// folder is gone or in the trash. If the name is taken there it gets
// "name (1)". Items deleted separately before their folder stay in the trash.
func (s *pgStore) Restore(ctx context.Context, kind, id string) (TrashRow, error) {
	var out TrashRow
	err := s.tx(ctx, func(tx pgx.Tx) error {
		t, err := getTrashed(ctx, tx, kind, id)
		if err != nil {
			return err
		}
		if err := lockBucket(ctx, tx, t.BucketID); err != nil {
			return err
		}
		if t, err = getTrashed(ctx, tx, kind, id); err != nil {
			return err
		}
		parent := t.ParentID
		if err := folderInBucket(ctx, tx, parent, t.BucketID); errors.Is(err, ErrNotFound) {
			parent = nil
		} else if err != nil {
			return err
		}
		name, err := freeName(t.Name, func(n string) (bool, error) {
			if kind == KindFolder {
				other, err := folderNamed(ctx, tx, t.BucketID, parent, n, id)
				return other != "", err
			}
			other, _, err := fileNamed(ctx, tx, t.BucketID, parent, n, id)
			if other != "" || err != nil {
				return true, err
			}
			return sessionNamed(ctx, tx, t.BucketID, parent, n)
		})
		if err != nil {
			return err
		}
		const unmark = `SET "trashedAt" = NULL, "trashedById" = NULL, "trashRootId" = NULL`
		if kind == KindFolder {
			if _, err := tx.Exec(ctx, `UPDATE "Folder" `+unmark+` WHERE "trashRootId" = $1`, id); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE "Folder" SET "name" = $2, "parentId" = $3, "updatedAt" = `+utcNow+` WHERE "id" = $1`,
				id, name, parent); err != nil {
				return err
			}
		} else if _, err := tx.Exec(ctx, `UPDATE "File" SET "name" = $2, "folderId" = $3, "updatedAt" = `+utcNow+` WHERE "id" = $1`,
			id, name, parent); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE "File" `+unmark+` WHERE "trashRootId" = $1`, id); err != nil {
			return err
		}
		// Sizes inside the subtree may be stale (an upload can finish into a
		// trashed folder), so recount rather than add.
		if err := recomputeSizes(ctx, tx, t.BucketID); err != nil {
			return err
		}
		t.Name, t.ParentID = name, parent
		out = t
		return nil
	})
	return out, err
}

// TrashedFiles lists the files that go when the item is purged.
func (s *pgStore) TrashedFiles(ctx context.Context, rootID string) ([]TreeFile, error) {
	rows, err := s.pool.Query(ctx, `SELECT "id", "userId", "s3Key", `+num(`"size"`)+`::bigint, "s3Key"
		FROM "File" WHERE "trashRootId" = $1 ORDER BY "s3Key"`, rootID)
	return collect(rows, err, func(r pgx.Row) (TreeFile, error) {
		var t TreeFile
		return t, r.Scan(&t.ID, &t.UserID, &t.Key, &t.Size, &t.Path)
	})
}

// Purge removes the records of a trashed item whose objects are gone:
// fileIDs, and the item's folders when every one of its files went. Files
// deleted separately inside it stay in the trash, at the bucket root.
func (s *pgStore) Purge(ctx context.Context, bucketID, rootID string, fileIDs []string, folders bool) (int, int, error) {
	var nFiles, nFolders int
	err := s.tx(ctx, func(tx pgx.Tx) error {
		if err := lockBucket(ctx, tx, bucketID); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `DELETE FROM "File" WHERE "trashRootId" = $1 AND "id" = ANY($2)
			RETURNING "userId", `+num(`"size"`)+`::bigint`, rootID, fileIDs)
		if err != nil {
			return err
		}
		byUser := map[string]int64{}
		for rows.Next() {
			var u string
			var n int64
			if err := rows.Scan(&u, &n); err != nil {
				rows.Close()
				return err
			}
			byUser[u] += n
			nFiles++
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for u, n := range byUser {
			if err := addToUser(ctx, tx, u, -n); err != nil {
				return err
			}
		}
		if folders {
			tag, err := tx.Exec(ctx, `DELETE FROM "Folder" WHERE "trashRootId" = $1`, rootID)
			if err != nil {
				return err
			}
			nFolders = int(tag.RowsAffected())
		}
		return nil
	})
	return nFiles, nFolders, err
}

// ExpiredTrash lists items deleted more than olderThan ago, oldest first.
func (s *pgStore) ExpiredTrash(ctx context.Context, olderThan time.Duration, limit int) ([]TrashRow, error) {
	const cutoff = `(` + utcNow + ` - make_interval(secs => $1))`
	rows, err := s.pool.Query(ctx, `SELECT * FROM (
			(`+trashFileSelect+` AND f."trashedAt" < `+cutoff+`)
			UNION ALL
			(`+trashFolderSelect+` AND d."trashedAt" < `+cutoff+`)
		) t ORDER BY t.trashed_at LIMIT $2`, olderThan.Seconds(), limit)
	return collect(rows, err, scanTrash)
}

func (s *pgStore) BucketOwner(ctx context.Context, bucketID string) (string, error) {
	var id string
	err := s.pool.QueryRow(ctx, `SELECT "userId" FROM "S3Credential" WHERE "id" = $1`, bucketID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	return id, err
}
