package files

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"path"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/flexibuckets/flexibuckets/server/internal/ids"
)

type pgStore struct{ pool *pgxpool.Pool }

func NewPGStore(pool *pgxpool.Pool) Store { return &pgStore{pool: pool} }

// querier is a pool or a transaction.
type querier interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

const utcNow = `(now() AT TIME ZONE 'UTC')`

// maxDepth stops runaway recursion if v1 data ever holds a folder cycle.
const maxDepth = 255

// num reads one of v1's size columns, which are text. Anything that is not a
// plain non-negative number (v1 could store negatives) counts as 0.
func num(col string) string {
	return `(CASE WHEN ` + col + ` ~ '^[0-9]{1,18}$' THEN ` + col + `::numeric ELSE 0 END)`
}

// eqOrNull appends v to args and returns "col = $n", or "col IS NULL".
func eqOrNull(col string, v *string, args *[]any) string {
	if v == nil {
		return col + " IS NULL"
	}
	*args = append(*args, *v)
	return fmt.Sprintf("%s = $%d", col, len(*args))
}

func (s *pgStore) tx(ctx context.Context, fn func(pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, s.pool, fn)
}

// lockBucket serialises changes to one bucket's tree, so name checks and
// size updates can't interleave.
func lockBucket(ctx context.Context, q querier, bucketID string) error {
	_, err := q.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('fb-files:' || $1))`, bucketID)
	return err
}

func isUnique(err error) bool {
	var pe *pgconn.PgError
	return errors.As(err, &pe) && pe.Code == "23505"
}

// ---- reads ----

var fileSelect = `SELECT f."id", f."s3CredentialId", f."folderId", f."name", f."type", ` + num(`f."size"`) + `::bigint,
	f."s3Key", f."userId", COALESCE(u."name", u."email", ''), sf."downloadUrl", sf."expiresAt", f."createdAt", f."updatedAt"
	FROM "File" f
	LEFT JOIN "User" u ON u."id" = f."userId"
	LEFT JOIN "SharedFile" sf ON sf."fileId" = f."id"`

func scanFile(row pgx.Row) (File, error) {
	var f File
	var token *string
	var exp *time.Time
	err := row.Scan(&f.ID, &f.BucketID, &f.FolderID, &f.Name, &f.Type, &f.Size, &f.Key, &f.UserID, &f.UploadedBy,
		&token, &exp, &f.CreatedAt, &f.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return File{}, ErrNotFound
	}
	if token != nil {
		f.Share = &Share{Token: *token, ExpiresAt: exp}
	}
	return f, err
}

var folderSelect = `SELECT d."id", d."s3CredentialId", d."parentId", d."name", ` + num(`d."size"`) + `::bigint,
	(SELECT count(*) FROM "File" x WHERE x."folderId" = d."id") + (SELECT count(*) FROM "Folder" y WHERE y."parentId" = d."id"),
	d."userId", sd."downloadUrl", sd."expiresAt", d."createdAt", d."updatedAt"
	FROM "Folder" d
	LEFT JOIN "SharedFolder" sd ON sd."folderId" = d."id"`

func scanFolder(row pgx.Row) (Folder, error) {
	var f Folder
	var token *string
	var exp *time.Time
	err := row.Scan(&f.ID, &f.BucketID, &f.ParentID, &f.Name, &f.Size, &f.Items, &f.UserID, &token, &exp, &f.CreatedAt, &f.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Folder{}, ErrNotFound
	}
	if token != nil {
		f.Share = &Share{Token: *token, ExpiresAt: exp}
	}
	return f, err
}

func collect[T any](rows pgx.Rows, err error, scan func(pgx.Row) (T, error)) ([]T, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []T{}
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func getFile(ctx context.Context, q querier, id string) (File, error) {
	return scanFile(q.QueryRow(ctx, fileSelect+` WHERE f."id" = $1`, id))
}

func getFolder(ctx context.Context, q querier, id string) (Folder, error) {
	return scanFolder(q.QueryRow(ctx, folderSelect+` WHERE d."id" = $1`, id))
}

func (s *pgStore) GetFile(ctx context.Context, id string) (File, error) {
	return getFile(ctx, s.pool, id)
}
func (s *pgStore) GetFolder(ctx context.Context, id string) (Folder, error) {
	return getFolder(ctx, s.pool, id)
}

func path_(ctx context.Context, q querier, folderID string) ([]Crumb, error) {
	rows, err := q.Query(ctx, `WITH RECURSIVE anc AS (
			SELECT "id", "parentId", "name", 0 AS depth FROM "Folder" WHERE "id" = $1
			UNION ALL
			SELECT f."id", f."parentId", f."name", a.depth + 1 FROM "Folder" f JOIN anc a ON f."id" = a."parentId"
			WHERE a.depth < $2
		) SELECT "id", "name" FROM anc ORDER BY depth DESC`, folderID, maxDepth)
	out, err := collect(rows, err, func(r pgx.Row) (Crumb, error) {
		var c Crumb
		return c, r.Scan(&c.ID, &c.Name)
	})
	if err == nil && len(out) == 0 {
		return nil, ErrNotFound
	}
	return out, err
}

func (s *pgStore) Path(ctx context.Context, folderID string) ([]Crumb, error) {
	return path_(ctx, s.pool, folderID)
}

func (s *pgStore) ListFolders(ctx context.Context, bucketID string, parentID *string) ([]Folder, error) {
	args := []any{bucketID}
	where := `d."s3CredentialId" = $1 AND ` + eqOrNull(`d."parentId"`, parentID, &args)
	rows, err := s.pool.Query(ctx, folderSelect+` WHERE `+where+` ORDER BY d."name", d."id"`, args...)
	return collect(rows, err, scanFolder)
}

func (s *pgStore) ListFiles(ctx context.Context, bucketID string, folderID *string, p Page) ([]File, error) {
	args := []any{bucketID}
	where := `f."s3CredentialId" = $1 AND ` + eqOrNull(`f."folderId"`, folderID, &args)
	if p.AfterID != "" {
		args = append(args, p.AfterName, p.AfterID)
		where += fmt.Sprintf(` AND (f."name", f."id") > ($%d, $%d)`, len(args)-1, len(args))
	}
	args = append(args, p.Limit)
	rows, err := s.pool.Query(ctx, fileSelect+` WHERE `+where+fmt.Sprintf(` ORDER BY f."name", f."id" LIMIT $%d`, len(args)), args...)
	return collect(rows, err, scanFile)
}

func likePattern(q string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return "%" + r.Replace(q) + "%"
}

func (s *pgStore) Search(ctx context.Context, bucketID, q string, limit int) ([]Folder, []File, error) {
	pat := likePattern(q)
	rows, err := s.pool.Query(ctx, folderSelect+` WHERE d."s3CredentialId" = $1 AND d."name" ILIKE $2 ESCAPE '\'
		ORDER BY d."name", d."id" LIMIT $3`, bucketID, pat, limit)
	folders, err := collect(rows, err, scanFolder)
	if err != nil {
		return nil, nil, err
	}
	rows, err = s.pool.Query(ctx, fileSelect+` WHERE f."s3CredentialId" = $1 AND (f."name" ILIKE $2 ESCAPE '\' OR f."type" ILIKE $2 ESCAPE '\')
		ORDER BY f."name", f."id" LIMIT $3`, bucketID, pat, limit)
	files, err := collect(rows, err, scanFile)
	return folders, files, err
}

// ---- size bookkeeping (v1 keeps sizes as text) ----

// addToFolders adds delta bytes to folderID and every folder above it.
func addToFolders(ctx context.Context, q querier, folderID *string, delta int64) error {
	if folderID == nil || delta == 0 {
		return nil
	}
	_, err := q.Exec(ctx, `WITH RECURSIVE anc AS (
			SELECT "id", "parentId", 0 AS depth FROM "Folder" WHERE "id" = $1
			UNION ALL
			SELECT f."id", f."parentId", a.depth + 1 FROM "Folder" f JOIN anc a ON f."id" = a."parentId" WHERE a.depth < $3
		)
		UPDATE "Folder" SET "size" = GREATEST(`+num(`"size"`)+` + $2::numeric, 0)::text
		WHERE "id" IN (SELECT "id" FROM anc)`, *folderID, delta, maxDepth)
	return err
}

func addToUser(ctx context.Context, q querier, userID string, delta int64) error {
	if delta == 0 {
		return nil
	}
	_, err := q.Exec(ctx, `UPDATE "User" SET "totalUploadSize" = GREATEST(`+num(`"totalUploadSize"`)+` + $2::numeric, 0)::text
		WHERE "id" = $1`, userID, delta)
	return err
}

// recomputeSizes sets every folder of the bucket to the bytes beneath it.
func recomputeSizes(ctx context.Context, q querier, bucketID string) error {
	_, err := q.Exec(ctx, `WITH RECURSIVE pairs AS (
			SELECT "id" AS root, "id", 0 AS depth FROM "Folder" WHERE "s3CredentialId" = $1
			UNION ALL
			SELECT p.root, f."id", p.depth + 1 FROM pairs p JOIN "Folder" f ON f."parentId" = p."id" WHERE p.depth < $2
		), sums AS (
			SELECT p.root, COALESCE(SUM(`+num(`x."size"`)+`), 0) AS s
			FROM pairs p LEFT JOIN "File" x ON x."folderId" = p."id" GROUP BY p.root
		)
		UPDATE "Folder" d SET "size" = sums.s::text FROM sums WHERE d."id" = sums.root AND d."size" <> sums.s::text`,
		bucketID, maxDepth)
	return err
}

// ---- folders ----

func folderInBucket(ctx context.Context, q querier, folderID *string, bucketID string) error {
	if folderID == nil {
		return nil
	}
	var b string
	err := q.QueryRow(ctx, `SELECT "s3CredentialId" FROM "Folder" WHERE "id" = $1`, *folderID).Scan(&b)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && b != bucketID) {
		return ErrNotFound
	}
	return err
}

// folderNamed returns the id of the folder called name under parentID.
func folderNamed(ctx context.Context, q querier, bucketID string, parentID *string, name, exceptID string) (string, error) {
	args := []any{bucketID, name, exceptID}
	var id string
	err := q.QueryRow(ctx, `SELECT "id" FROM "Folder" WHERE "s3CredentialId" = $1 AND "name" = $2 AND "id" <> $3 AND `+
		eqOrNull(`"parentId"`, parentID, &args)+` ORDER BY "createdAt" LIMIT 1`, args...).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return id, err
}

func insertFolder(ctx context.Context, q querier, f Folder) (string, error) {
	id := ids.New()
	_, err := q.Exec(ctx, `INSERT INTO "Folder" ("id", "name", "userId", "parentId", "s3CredentialId", "size", "isShared", "createdAt", "updatedAt")
		VALUES ($1, $2, $3, $4, $5, '0', false, `+utcNow+`, `+utcNow+`)`, id, f.Name, f.UserID, f.ParentID, f.BucketID)
	return id, err
}

func (s *pgStore) CreateFolder(ctx context.Context, f Folder) (Folder, error) {
	var out Folder
	err := s.tx(ctx, func(tx pgx.Tx) error {
		if err := lockBucket(ctx, tx, f.BucketID); err != nil {
			return err
		}
		if err := folderInBucket(ctx, tx, f.ParentID, f.BucketID); err != nil {
			return err
		}
		if id, err := folderNamed(ctx, tx, f.BucketID, f.ParentID, f.Name, ""); err != nil {
			return err
		} else if id != "" {
			return &NameTakenError{Kind: "folder", ExistingID: id}
		}
		id, err := insertFolder(ctx, tx, f)
		if err != nil {
			return err
		}
		out, err = getFolder(ctx, tx, id)
		return err
	})
	return out, err
}

func (s *pgStore) EnsurePath(ctx context.Context, bucketID, userID string, parentID *string, names []string) (Folder, int, error) {
	var out Folder
	created := 0
	err := s.tx(ctx, func(tx pgx.Tx) error {
		if err := lockBucket(ctx, tx, bucketID); err != nil {
			return err
		}
		if err := folderInBucket(ctx, tx, parentID, bucketID); err != nil {
			return err
		}
		cur := parentID
		for _, n := range names {
			id, err := folderNamed(ctx, tx, bucketID, cur, n, "")
			if err != nil {
				return err
			}
			if id == "" {
				if id, err = insertFolder(ctx, tx, Folder{BucketID: bucketID, UserID: userID, ParentID: cur, Name: n}); err != nil {
					return err
				}
				created++
			}
			cur = &id
		}
		var err error
		out, err = getFolder(ctx, tx, *cur)
		return err
	})
	return out, created, err
}

// ErrIntoItself: a folder can't move under itself.
var ErrIntoItself = &ValidationError{Msg: "A folder can't be moved into itself or one of its subfolders."}

func (s *pgStore) UpdateFolder(ctx context.Context, id string, name *string, newParent **string) (Folder, error) {
	var out Folder
	err := s.tx(ctx, func(tx pgx.Tx) error {
		cur, err := getFolder(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := lockBucket(ctx, tx, cur.BucketID); err != nil {
			return err
		}
		if cur, err = getFolder(ctx, tx, id); err != nil { // as of holding the lock
			return err
		}
		parent := cur.ParentID
		moved := false
		if newParent != nil && !sameID(*newParent, cur.ParentID) {
			parent, moved = *newParent, true
			if err := folderInBucket(ctx, tx, parent, cur.BucketID); err != nil {
				return err
			}
			if parent != nil {
				crumbs, err := path_(ctx, tx, *parent)
				if err != nil {
					return err
				}
				for _, c := range crumbs {
					if c.ID == id {
						return ErrIntoItself
					}
				}
			}
		}
		newName := cur.Name
		if name != nil {
			newName = *name
		}
		if moved || newName != cur.Name {
			if other, err := folderNamed(ctx, tx, cur.BucketID, parent, newName, id); err != nil {
				return err
			} else if other != "" {
				return &NameTakenError{Kind: "folder", ExistingID: other}
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE "Folder" SET "name" = $2, "parentId" = $3, "updatedAt" = `+utcNow+` WHERE "id" = $1`,
			id, newName, parent); err != nil {
			return err
		}
		if moved {
			if err := addToFolders(ctx, tx, cur.ParentID, -cur.Size); err != nil {
				return err
			}
			if err := addToFolders(ctx, tx, parent, cur.Size); err != nil {
				return err
			}
		}
		out, err = getFolder(ctx, tx, id)
		return err
	})
	return out, err
}

func sameID(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

const subtreeCTE = `sub AS (
		SELECT "id", ''::text AS path, 0 AS depth FROM "Folder" WHERE "id" = $1
		UNION ALL
		SELECT f."id", s.path || f."name" || '/', s.depth + 1 FROM "Folder" f JOIN sub s ON f."parentId" = s."id" WHERE s.depth < 255
	)`

func (s *pgStore) TreeFiles(ctx context.Context, folderID string) ([]TreeFile, error) {
	rows, err := s.pool.Query(ctx, `WITH RECURSIVE `+subtreeCTE+`
		SELECT x."id", x."userId", x."s3Key", `+num(`x."size"`)+`::bigint, s.path || x."name"
		FROM sub s JOIN "File" x ON x."folderId" = s."id" ORDER BY 5`, folderID)
	return collect(rows, err, func(r pgx.Row) (TreeFile, error) {
		var t TreeFile
		return t, r.Scan(&t.ID, &t.UserID, &t.Key, &t.Size, &t.Path)
	})
}

func (s *pgStore) DeleteTree(ctx context.Context, folderID string, fileIDs []string) (int, int, error) {
	var nFiles, nFolders int
	err := s.tx(ctx, func(tx pgx.Tx) error {
		root, err := getFolder(ctx, tx, folderID)
		if err != nil {
			return err
		}
		if err := lockBucket(ctx, tx, root.BucketID); err != nil {
			return err
		}
		// Only files that really are under the folder.
		rows, err := tx.Query(ctx, `WITH RECURSIVE `+subtreeCTE+`
			DELETE FROM "File" x USING sub s WHERE x."folderId" = s."id" AND x."id" = ANY($2)
			RETURNING x."userId", x."folderId", `+num(`x."size"`)+`::bigint`, folderID, fileIDs)
		if err != nil {
			return err
		}
		byUser := map[string]int64{}
		byFolder := map[string]int64{}
		for rows.Next() {
			var u, f string
			var size int64
			if err := rows.Scan(&u, &f, &size); err != nil {
				rows.Close()
				return err
			}
			byUser[u] += size
			byFolder[f] += size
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
		for f, n := range byFolder {
			if err := addToFolders(ctx, tx, &f, -n); err != nil {
				return err
			}
		}
		// Remove every folder whose whole subtree is now empty. Folders still
		// holding files (their objects could not be deleted) stay, along
		// with the folders above them.
		tag, err := tx.Exec(ctx, `WITH RECURSIVE `+subtreeCTE+`, pairs AS (
				SELECT "id" AS root, "id", 0 AS depth FROM sub
				UNION ALL
				SELECT p.root, f."id", p.depth + 1 FROM pairs p JOIN "Folder" f ON f."parentId" = p."id" WHERE p.depth < 255
			)
			DELETE FROM "Folder" WHERE "id" IN (
				SELECT p.root FROM pairs p LEFT JOIN "File" x ON x."folderId" = p."id"
				GROUP BY p.root HAVING count(x."id") = 0
			)`, folderID)
		nFolders = int(tag.RowsAffected())
		return err
	})
	return nFiles, nFolders, err
}

// ---- files ----

func fileNamed(ctx context.Context, q querier, bucketID string, folderID *string, name, exceptID string) (id, key string, err error) {
	args := []any{bucketID, name, exceptID}
	err = q.QueryRow(ctx, `SELECT "id", "s3Key" FROM "File" WHERE "s3CredentialId" = $1 AND "name" = $2 AND "id" <> $3 AND `+
		eqOrNull(`"folderId"`, folderID, &args)+` ORDER BY "createdAt" LIMIT 1`, args...).Scan(&id, &key)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", nil
	}
	return id, key, err
}

func sessionNamed(ctx context.Context, q querier, bucketID string, folderID *string, name string) (bool, error) {
	args := []any{bucketID, name}
	var ok bool
	err := q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM fb_upload_sessions WHERE credential_id = $1 AND name = $2 AND `+
		eqOrNull(`folder_id`, folderID, &args)+`)`, args...).Scan(&ok)
	return ok, err
}

func (s *pgStore) UpdateFile(ctx context.Context, id string, name *string, newFolder **string) (File, error) {
	var out File
	err := s.tx(ctx, func(tx pgx.Tx) error {
		cur, err := getFile(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := lockBucket(ctx, tx, cur.BucketID); err != nil {
			return err
		}
		if cur, err = getFile(ctx, tx, id); err != nil { // as of holding the lock
			return err
		}
		folder := cur.FolderID
		moved := false
		if newFolder != nil && !sameID(*newFolder, cur.FolderID) {
			folder, moved = *newFolder, true
			if err := folderInBucket(ctx, tx, folder, cur.BucketID); err != nil {
				return err
			}
		}
		newName := cur.Name
		if name != nil {
			newName = *name
		}
		if moved || newName != cur.Name {
			if other, _, err := fileNamed(ctx, tx, cur.BucketID, folder, newName, id); err != nil {
				return err
			} else if other != "" {
				return &NameTakenError{Kind: "file", ExistingID: other}
			}
			if busy, err := sessionNamed(ctx, tx, cur.BucketID, folder, newName); err != nil {
				return err
			} else if busy {
				return ErrBusy
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE "File" SET "name" = $2, "folderId" = $3, "updatedAt" = `+utcNow+` WHERE "id" = $1`,
			id, newName, folder); err != nil {
			return err
		}
		if moved {
			if err := addToFolders(ctx, tx, cur.FolderID, -cur.Size); err != nil {
				return err
			}
			if err := addToFolders(ctx, tx, folder, cur.Size); err != nil {
				return err
			}
		}
		out, err = getFile(ctx, tx, id)
		return err
	})
	return out, err
}

func (s *pgStore) DeleteFile(ctx context.Context, id string) (File, error) {
	var out File
	err := s.tx(ctx, func(tx pgx.Tx) error {
		f, err := getFile(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := lockBucket(ctx, tx, f.BucketID); err != nil {
			return err
		}
		if f, err = getFile(ctx, tx, id); err != nil { // as of holding the lock
			return err
		}
		tag, err := tx.Exec(ctx, `DELETE FROM "File" WHERE "id" = $1`, id)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		if err := addToUser(ctx, tx, f.UserID, -f.Size); err != nil {
			return err
		}
		if err := addToFolders(ctx, tx, f.FolderID, -f.Size); err != nil {
			return err
		}
		out = f
		return nil
	})
	return out, err
}

// ---- uploads ----

// WithSuffix inserts suffix before the last extension:
// WithSuffix("a.txt", " (1)") is "a (1).txt"; a name without an extension
// (or a dotfile such as ".env") gets it at the end.
func WithSuffix(name, suffix string) string {
	ext := path.Ext(name)
	if ext == name || ext == "" {
		return name + suffix
	}
	return strings.TrimSuffix(name, ext) + suffix + ext
}

func keyTaken(ctx context.Context, q querier, bucketID, key string) (bool, error) {
	var ok bool
	err := q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM "File" WHERE "s3CredentialId" = $1 AND "s3Key" = $2)
		OR EXISTS (SELECT 1 FROM fb_upload_sessions WHERE credential_id = $1 AND s3_key = $2)`, bucketID, key).Scan(&ok)
	return ok, err
}

func randomTag() string {
	const a = "abcdefghijkmnpqrstuvwxyz23456789"
	b := make([]byte, 5)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = a[int(b[i])%len(a)]
	}
	return string(b)
}

func (s *pgStore) ReserveUpload(ctx context.Context, ss Session, c Conflict) (Session, error) {
	err := s.tx(ctx, func(tx pgx.Tx) error {
		if err := lockBucket(ctx, tx, ss.BucketID); err != nil {
			return err
		}
		prefix := ""
		if ss.FolderID != nil {
			if err := folderInBucket(ctx, tx, ss.FolderID, ss.BucketID); err != nil {
				return err
			}
			crumbs, err := path_(ctx, tx, *ss.FolderID)
			if err != nil {
				return err
			}
			for _, cr := range crumbs {
				prefix += cr.Name + "/"
			}
		}

		name := ss.Name
		existingID, existingKey, err := fileNamed(ctx, tx, ss.BucketID, ss.FolderID, name, "")
		if err != nil {
			return err
		}
		busy, err := sessionNamed(ctx, tx, ss.BucketID, ss.FolderID, name)
		if err != nil {
			return err
		}
		switch {
		case c == ConflictFail && existingID != "":
			return &NameTakenError{Kind: "file", ExistingID: existingID}
		case (c == ConflictFail || c == ConflictReplace) && busy:
			return ErrBusy
		case c == ConflictReplace && existingID != "":
			ss.Replace, ss.FileID, ss.Key = true, existingID, existingKey
		case existingID != "" || busy: // rename
			found := false
			for i := 1; i < 1000 && !found; i++ {
				cand := WithSuffix(ss.Name, fmt.Sprintf(" (%d)", i))
				id, _, err := fileNamed(ctx, tx, ss.BucketID, ss.FolderID, cand, "")
				if err != nil {
					return err
				}
				b, err := sessionNamed(ctx, tx, ss.BucketID, ss.FolderID, cand)
				if err != nil {
					return err
				}
				if id == "" && !b {
					name, found = cand, true
				}
			}
			if !found {
				return &ValidationError{Msg: "Too many files with this name in the folder."}
			}
		}
		ss.Name = name

		if !ss.Replace {
			// The name is free in this folder, but an object key can still be
			// in use: a renamed or moved file keeps its original key.
			ss.Key = prefix + name
			for i := 0; ; i++ {
				taken, err := keyTaken(ctx, tx, ss.BucketID, ss.Key)
				if err != nil {
					return err
				}
				if !taken {
					break
				}
				if i == 10 {
					return ErrBusy
				}
				ss.Key = prefix + WithSuffix(name, "-"+randomTag())
			}
		}
		if len(ss.Key) > 1024 {
			return &ValidationError{Msg: fmt.Sprintf("The full path is %d bytes; S3 allows 1024. Use a shorter name or fewer folders.", len(ss.Key))}
		}
		_, err = tx.Exec(ctx, `INSERT INTO fb_upload_sessions (id, user_id, credential_id, folder_id, file_id, replace, name,
				content_type, size, s3_key, part_size, created_at, expires_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)`,
			ss.ID, ss.UserID, ss.BucketID, ss.FolderID, ss.FileID, ss.Replace, ss.Name,
			ss.ContentType, ss.Size, ss.Key, ss.PartSize, ss.CreatedAt, ss.ExpiresAt)
		if isUnique(err) {
			return ErrBusy
		}
		return err
	})
	return ss, err
}

func (s *pgStore) SetMultipart(ctx context.Context, sessionID, uploadID string) error {
	_, err := s.pool.Exec(ctx, `UPDATE fb_upload_sessions SET multipart_id = $2 WHERE id = $1`, sessionID, uploadID)
	return err
}

const sessionCols = `id, user_id, credential_id, folder_id, file_id, replace, name, content_type, size, s3_key,
	COALESCE(multipart_id, ''), part_size, created_at, expires_at`

func scanSession(r pgx.Row) (Session, error) {
	var s Session
	err := r.Scan(&s.ID, &s.UserID, &s.BucketID, &s.FolderID, &s.FileID, &s.Replace, &s.Name, &s.ContentType, &s.Size,
		&s.Key, &s.MultipartID, &s.PartSize, &s.CreatedAt, &s.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Session{}, ErrNotFound
	}
	return s, err
}

func (s *pgStore) GetSession(ctx context.Context, id string) (Session, error) {
	return scanSession(s.pool.QueryRow(ctx, `SELECT `+sessionCols+` FROM fb_upload_sessions WHERE id = $1`, id))
}

func (s *pgStore) GetSessionByFile(ctx context.Context, fileID string) (Session, error) {
	return scanSession(s.pool.QueryRow(ctx, `SELECT `+sessionCols+` FROM fb_upload_sessions WHERE file_id = $1
		ORDER BY created_at DESC LIMIT 1`, fileID))
}

func (s *pgStore) DeleteSession(ctx context.Context, id string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM fb_upload_sessions WHERE id = $1`, id)
	return err
}

func (s *pgStore) ExpiredSessions(ctx context.Context, limit int) ([]Session, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+sessionCols+` FROM fb_upload_sessions WHERE expires_at < now()
		ORDER BY expires_at LIMIT $1`, limit)
	return collect(rows, err, scanSession)
}

func (s *pgStore) CompleteUpload(ctx context.Context, sessionID string, size int64) (File, error) {
	var out File
	err := s.tx(ctx, func(tx pgx.Tx) error {
		ss, err := scanSession(tx.QueryRow(ctx, `SELECT `+sessionCols+` FROM fb_upload_sessions WHERE id = $1 FOR UPDATE`, sessionID))
		if err != nil {
			return err
		}
		if err := lockBucket(ctx, tx, ss.BucketID); err != nil {
			return err
		}
		replaced := false
		if ss.Replace {
			var userID string
			var folderID *string
			var old int64
			err := tx.QueryRow(ctx, `SELECT "userId", "folderId", `+num(`"size"`)+`::bigint FROM "File" WHERE "id" = $1 FOR UPDATE`,
				ss.FileID).Scan(&userID, &folderID, &old)
			switch {
			case err == nil:
				if _, err := tx.Exec(ctx, `UPDATE "File" SET "size" = $2, "type" = $3, "updatedAt" = `+utcNow+` WHERE "id" = $1`,
					ss.FileID, fmt.Sprint(size), ss.ContentType); err != nil {
					return err
				}
				if err := addToUser(ctx, tx, userID, size-old); err != nil {
					return err
				}
				if err := addToFolders(ctx, tx, folderID, size-old); err != nil {
					return err
				}
				replaced = true
			case !errors.Is(err, pgx.ErrNoRows):
				return err
			}
			// The file was deleted while it was being replaced: record it anew.
		}
		if !replaced {
			_, err := tx.Exec(ctx, `INSERT INTO "File" ("id", "name", "type", "size", "s3Key", "userId", "folderId", "s3CredentialId",
					"isShared", "createdAt", "updatedAt")
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, false, `+utcNow+`, `+utcNow+`)`,
				ss.FileID, ss.Name, ss.ContentType, fmt.Sprint(size), ss.Key, ss.UserID, ss.FolderID, ss.BucketID)
			if isUnique(err) {
				return ErrBusy
			}
			if err != nil {
				return err
			}
			if err := addToUser(ctx, tx, ss.UserID, size); err != nil {
				return err
			}
			if err := addToFolders(ctx, tx, ss.FolderID, size); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `DELETE FROM fb_upload_sessions WHERE id = $1`, sessionID); err != nil {
			return err
		}
		out, err = getFile(ctx, tx, ss.FileID)
		return err
	})
	return out, err
}

// ---- import ----

func (s *pgStore) KnownKeys(ctx context.Context, bucketID string) (map[string]bool, error) {
	return knownKeys(ctx, s.pool, bucketID)
}

func knownKeys(ctx context.Context, q querier, bucketID string) (map[string]bool, error) {
	rows, err := q.Query(ctx, `SELECT "s3Key" FROM "File" WHERE "s3CredentialId" = $1`, bucketID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		out[k] = true
	}
	return out, rows.Err()
}

// folderPaths maps "a/b" to the id of that folder, for every folder of the bucket.
func folderPaths(ctx context.Context, q querier, bucketID string) (map[string]string, error) {
	type node struct {
		name   string
		parent *string
	}
	rows, err := q.Query(ctx, `SELECT "id", "name", "parentId" FROM "Folder" WHERE "s3CredentialId" = $1 ORDER BY "createdAt"`, bucketID)
	if err != nil {
		return nil, err
	}
	nodes := map[string]node{}
	var order []string
	for rows.Next() {
		var id string
		var n node
		if err := rows.Scan(&id, &n.name, &n.parent); err != nil {
			rows.Close()
			return nil, err
		}
		nodes[id] = n
		order = append(order, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	memo := map[string]string{}
	var full func(id string, depth int) (string, bool)
	full = func(id string, depth int) (string, bool) {
		if p, ok := memo[id]; ok {
			return p, true
		}
		n, ok := nodes[id]
		if !ok || depth > maxDepth {
			return "", false
		}
		p := n.name
		if n.parent != nil {
			pp, ok := full(*n.parent, depth+1)
			if !ok {
				return "", false
			}
			p = pp + "/" + n.name
		}
		memo[id] = p
		return p, true
	}
	out := map[string]string{}
	for _, id := range order {
		if p, ok := full(id, 0); ok {
			if _, dup := out[p]; !dup { // keep the oldest of duplicate names
				out[p] = id
			}
		}
	}
	return out, nil
}

func (s *pgStore) Import(ctx context.Context, bucketID, userID string, objs []ImportObject) (ImportResult, error) {
	var res ImportResult
	err := s.tx(ctx, func(tx pgx.Tx) error {
		if err := lockBucket(ctx, tx, bucketID); err != nil {
			return err
		}
		known, err := knownKeys(ctx, tx, bucketID)
		if err != nil {
			return err
		}
		paths, err := folderPaths(ctx, tx, bucketID)
		if err != nil {
			return err
		}
		var ensure func(p string) (*string, error)
		ensure = func(p string) (*string, error) {
			if p == "" {
				return nil, nil
			}
			if id, ok := paths[p]; ok {
				return &id, nil
			}
			parentPath, name := "", p
			if i := strings.LastIndex(p, "/"); i >= 0 {
				parentPath, name = p[:i], p[i+1:]
			}
			parent, err := ensure(parentPath)
			if err != nil {
				return nil, err
			}
			id, err := insertFolder(ctx, tx, Folder{BucketID: bucketID, UserID: userID, ParentID: parent, Name: name})
			if err != nil {
				return nil, err
			}
			paths[p] = id
			res.Folders++
			return &id, nil
		}

		now := time.Now().UTC()
		var rowsIn [][]any
		for _, o := range objs {
			if known[o.Key] {
				res.Skipped++
				continue
			}
			segs := splitKey(o.Key)
			if len(segs) == 0 {
				continue
			}
			if strings.HasSuffix(o.Key, "/") { // folder marker
				if _, err := ensure(strings.Join(segs, "/")); err != nil {
					return err
				}
				continue
			}
			folder, err := ensure(strings.Join(segs[:len(segs)-1], "/"))
			if err != nil {
				return err
			}
			rowsIn = append(rowsIn, []any{ids.New(), segs[len(segs)-1], o.Type, fmt.Sprint(o.Size), o.Key, userID,
				folder, bucketID, false, now, now})
			known[o.Key] = true
			res.Files++
			res.Bytes += o.Size
		}
		if len(rowsIn) > 0 {
			if _, err := tx.CopyFrom(ctx, pgx.Identifier{"File"},
				[]string{"id", "name", "type", "size", "s3Key", "userId", "folderId", "s3CredentialId", "isShared", "createdAt", "updatedAt"},
				pgx.CopyFromRows(rowsIn)); err != nil {
				return err
			}
		}
		if err := addToUser(ctx, tx, userID, res.Bytes); err != nil {
			return err
		}
		return recomputeSizes(ctx, tx, bucketID)
	})
	return res, err
}

// splitKey turns "a//b/c.txt" into [a b c.txt].
func splitKey(k string) []string {
	var out []string
	for _, s := range strings.Split(k, "/") {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}
