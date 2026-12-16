package buckets

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type pgStore struct{ pool *pgxpool.Pool }

func NewPGStore(pool *pgxpool.Pool) Store { return &pgStore{pool: pool} }

const utcNow = `(now() AT TIME ZONE 'UTC')`

const credCols = `c."id", c."userId", c."bucket", c."region", COALESCE(c."provider"::text, ''), c."endpointUrl",
	c."accessKey", c."secretKey", COALESCE(c."credentialHash", ''), c."createdAt", c."updatedAt"`

// rowQuery joins the team share (if any) and whether $1 is in that team.
const rowQuery = `SELECT ` + credCols + `,
	t."id", t."name", tsb."name", tsb."permissions"::text, tm."userId" IS NOT NULL
	FROM "S3Credential" c
	LEFT JOIN "TeamSharedBucket" tsb ON tsb."s3CredentialId" = c."id"
	LEFT JOIN "Team" t ON t."id" = tsb."teamId"
	LEFT JOIN "TeamMember" tm ON tm."teamId" = t."id" AND tm."userId" = $1`

func scanRow(row pgx.Row) (Row, error) {
	var r Row
	var teamID, teamName, display, perm *string
	err := row.Scan(&r.ID, &r.UserID, &r.Bucket, &r.Region, &r.Provider, &r.Endpoint,
		&r.AccessKeyEnc, &r.SecretKeyEnc, &r.Hash, &r.CreatedAt, &r.UpdatedAt,
		&teamID, &teamName, &display, &perm, &r.IsTeamMember)
	if errors.Is(err, pgx.ErrNoRows) {
		return Row{}, ErrNotFound
	}
	if err != nil {
		return Row{}, err
	}
	if teamID != nil {
		r.Team = &TeamShare{TeamID: *teamID, TeamName: deref(teamName), DisplayName: deref(display), Permission: Permission(deref(perm))}
	}
	return r, nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func (s *pgStore) ListForUser(ctx context.Context, userID string) ([]Row, error) {
	rows, err := s.pool.Query(ctx, rowQuery+` WHERE c."userId" = $1 OR tm."userId" IS NOT NULL ORDER BY c."createdAt", c."id"`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Row
	for rows.Next() {
		r, err := scanRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *pgStore) GetForUser(ctx context.Context, id, userID string) (Row, error) {
	return scanRow(s.pool.QueryRow(ctx, rowQuery+` WHERE c."id" = $2`, userID, id))
}

func (s *pgStore) CountOwned(ctx context.Context, userID string) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, `SELECT count(*) FROM "S3Credential" WHERE "userId" = $1`, userID).Scan(&n)
	return n, err
}

func scanCred(row pgx.Row) (Credential, error) {
	var c Credential
	err := row.Scan(&c.ID, &c.UserID, &c.Bucket, &c.Region, &c.Provider, &c.Endpoint,
		&c.AccessKeyEnc, &c.SecretKeyEnc, &c.Hash, &c.CreatedAt, &c.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Credential{}, ErrNotFound
	}
	return c, err
}

func mapUnique(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return ErrDuplicate
	}
	return err
}

func (s *pgStore) Insert(ctx context.Context, c Credential) (Credential, error) {
	out, err := scanCred(s.pool.QueryRow(ctx, `INSERT INTO "S3Credential" AS c
		("id", "userId", "bucket", "region", "provider", "endpointUrl", "accessKey", "secretKey", "credentialHash", "createdAt", "updatedAt")
		VALUES ($1, $2, $3, $4, NULLIF($5, '')::"S3Provider", $6, $7, $8, $9, `+utcNow+`, `+utcNow+`)
		RETURNING `+credCols,
		c.ID, c.UserID, c.Bucket, c.Region, c.Provider, c.Endpoint, c.AccessKeyEnc, c.SecretKeyEnc, c.Hash))
	return out, mapUnique(err)
}

func (s *pgStore) Update(ctx context.Context, c Credential) (Credential, error) {
	out, err := scanCred(s.pool.QueryRow(ctx, `UPDATE "S3Credential" AS c SET
		"region" = $2, "provider" = NULLIF($3, '')::"S3Provider", "endpointUrl" = $4,
		"accessKey" = $5, "secretKey" = $6, "credentialHash" = $7, "updatedAt" = `+utcNow+`
		WHERE c."id" = $1 RETURNING `+credCols,
		c.ID, c.Region, c.Provider, c.Endpoint, c.AccessKeyEnc, c.SecretKeyEnc, c.Hash))
	return out, mapUnique(err)
}

// Delete removes metadata only. SharedFile and SharedFolder rows cascade from
// File and Folder; TeamSharedBucket and PublicUploadLink cascade from
// S3Credential. File and Folder reference S3Credential with RESTRICT, so
// they go first.
func (s *pgStore) ListAll(ctx context.Context) ([]Credential, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+credCols+` FROM "S3Credential" c ORDER BY c."createdAt", c."id"`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Credential
	for rows.Next() {
		c, err := scanCred(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *pgStore) Delete(ctx context.Context, id string) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM "File" WHERE "s3CredentialId" = $1`, id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM "Folder" WHERE "s3CredentialId" = $1`, id); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `DELETE FROM "S3Credential" WHERE "id" = $1`, id)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return nil
	})
}

func (s *pgStore) Counts(ctx context.Context, id string) (Counts, error) {
	var c Counts
	err := s.pool.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM "File" WHERE "s3CredentialId" = $1 AND "trashedAt" IS NULL),
		(SELECT count(*) FROM "Folder" WHERE "s3CredentialId" = $1 AND "trashedAt" IS NULL)`, id).Scan(&c.Files, &c.Folders)
	return c, err
}
