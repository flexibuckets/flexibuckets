package auth

import (
	"context"
	"errors"
	"time"

	"github.com/flexibuckets/flexibuckets/server/internal/ids"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Prisma tables store "timestamp without time zone" in UTC, so writes use
// utcNow rather than now(), which would follow the server's TimeZone setting.
const utcNow = `(now() AT TIME ZONE 'UTC')`

// advisory lock key for user creation (first-user-is-admin race).
const createUserLockKey = 0x75736572 // "user"

type pgStore struct{ pool *pgxpool.Pool }

func NewPGStore(pool *pgxpool.Pool) Store { return &pgStore{pool: pool} }

const userCols = `"id", "email", COALESCE("name", ''), COALESCE("image", ''), "isAdmin", COALESCE("password", '')`

func scanUser(row pgx.Row) (User, error) {
	var u User
	err := row.Scan(&u.ID, &u.Email, &u.Name, &u.Image, &u.IsAdmin, &u.PasswordHash)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrNotFound
	}
	return u, err
}

// UserByEmail prefers an exact match (v1 stored emails as typed), then falls
// back to a case-insensitive one.
func (s *pgStore) UserByEmail(ctx context.Context, email string) (User, error) {
	return scanUser(s.pool.QueryRow(ctx, `SELECT `+userCols+` FROM "User"
		WHERE "email" = $1 OR lower("email") = lower($1)
		ORDER BY ("email" = $1) DESC LIMIT 1`, email))
}

func (s *pgStore) UserByID(ctx context.Context, id string) (User, error) {
	return scanUser(s.pool.QueryRow(ctx, `SELECT `+userCols+` FROM "User" WHERE "id" = $1`, id))
}

func (s *pgStore) SetupState(ctx context.Context) (int, bool, error) {
	return setupState(ctx, s.pool)
}

type querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func setupState(ctx context.Context, q querier) (int, bool, error) {
	var count int
	var allowed bool
	err := q.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM "User"),
		COALESCE((SELECT "allowSignups" FROM "settings" ORDER BY "createdAt" DESC LIMIT 1), false)`).
		Scan(&count, &allowed)
	return count, allowed, err
}

func (s *pgStore) CreateUser(ctx context.Context, nu NewUser, policy AdminPolicy) (User, error) {
	var out User
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, createUserLockKey); err != nil {
			return err
		}
		count, allowed, err := setupState(ctx, tx)
		if err != nil {
			return err
		}
		isAdmin, err := policy(count, allowed)
		if err != nil {
			return err
		}
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM "User" WHERE lower("email") = lower($1))`, nu.Email).Scan(&exists); err != nil {
			return err
		}
		if exists {
			return ErrEmailTaken
		}
		var name any
		if nu.Name != "" {
			name = nu.Name
		}
		out, err = scanUser(tx.QueryRow(ctx, `INSERT INTO "User" ("id", "email", "name", "password", "isAdmin", "createdAt", "updatedAt")
			VALUES ($1, $2, $3, $4, $5, `+utcNow+`, `+utcNow+`)
			RETURNING `+userCols, nu.ID, nu.Email, name, nu.PasswordHash, isAdmin))
		return err
	})
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" { // unique_violation
		return User{}, ErrEmailTaken
	}
	return out, err
}

func (s *pgStore) CreateSession(ctx context.Context, ss Session) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO auth_sessions (id, user_id, expires_at, last_seen_at, user_agent, ip_address)
		VALUES ($1, $2, $3, $4, NULLIF($5, ''), NULLIF($6, ''))`,
		ss.ID, ss.UserID, ss.ExpiresAt, ss.LastSeenAt, ss.UserAgent, ss.IP)
	return err
}

func (s *pgStore) SessionByID(ctx context.Context, id string, now time.Time) (Session, error) {
	var ss Session
	err := s.pool.QueryRow(ctx, `SELECT id, user_id, expires_at, last_seen_at, COALESCE(user_agent, ''), COALESCE(ip_address, '')
		FROM auth_sessions WHERE id = $1 AND expires_at > $2`, id, now).
		Scan(&ss.ID, &ss.UserID, &ss.ExpiresAt, &ss.LastSeenAt, &ss.UserAgent, &ss.IP)
	if errors.Is(err, pgx.ErrNoRows) {
		return Session{}, ErrNotFound
	}
	return ss, err
}

func (s *pgStore) TouchSession(ctx context.Context, id string, lastSeen, expires time.Time) error {
	_, err := s.pool.Exec(ctx, `UPDATE auth_sessions SET last_seen_at = $2, expires_at = $3 WHERE id = $1`, id, lastSeen, expires)
	return err
}

func (s *pgStore) DeleteSession(ctx context.Context, id string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM auth_sessions WHERE id = $1`, id)
	return err
}

func (s *pgStore) DeleteExpiredSessions(ctx context.Context, now time.Time) (int64, error) {
	tag, err := s.pool.Exec(ctx, `DELETE FROM auth_sessions WHERE expires_at <= $1`, now)
	if err != nil {
		return 0, err
	}
	// Expired reset links go with them.
	_, err = s.pool.Exec(ctx, `DELETE FROM fb_password_resets WHERE expires_at <= $1`, now)
	return tag.RowsAffected(), err
}

func (s *pgStore) UserByAPIKeyHash(ctx context.Context, hash string) (User, APIKey, error) {
	var u User
	var k APIKey
	err := s.pool.QueryRow(ctx, `WITH k AS (
			SELECT "id", "userId", "readOnly" FROM "ApiKey"
			WHERE "hashedKey" = $1 AND ("expiresAt" IS NULL OR "expiresAt" > `+utcNow+`)
		), touch AS (
			UPDATE "ApiKey" SET "lastUsedAt" = `+utcNow+`
			WHERE "id" = (SELECT "id" FROM k)
				AND ("lastUsedAt" IS NULL OR "lastUsedAt" < `+utcNow+` - interval '1 minute')
		)
		SELECT u."id", u."email", COALESCE(u."name", ''), COALESCE(u."image", ''), u."isAdmin", COALESCE(u."password", ''),
			k."id", k."readOnly"
		FROM "User" u JOIN k ON k."userId" = u."id"`, hash).
		Scan(&u.ID, &u.Email, &u.Name, &u.Image, &u.IsAdmin, &u.PasswordHash, &k.ID, &k.ReadOnly)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, APIKey{}, ErrNotFound
	}
	return u, k, err
}

func (s *pgStore) SetName(ctx context.Context, userID, name string) (User, error) {
	return scanUser(s.pool.QueryRow(ctx, `UPDATE "User" SET "name" = NULLIF($2, ''), "updatedAt" = `+utcNow+`
		WHERE "id" = $1 RETURNING `+userCols, userID, name))
}

func (s *pgStore) SetPassword(ctx context.Context, userID, hash string) error {
	tag, err := s.pool.Exec(ctx, `UPDATE "User" SET "password" = $2, "updatedAt" = `+utcNow+` WHERE "id" = $1`, userID, hash)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

func (s *pgStore) DeleteUserSessions(ctx context.Context, userID, keepID string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM auth_sessions WHERE user_id = $1 AND id <> $2`, userID, keepID)
	return err
}

func (s *pgStore) CreatePasswordReset(ctx context.Context, id, userID string, created, expires time.Time) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO fb_password_resets (id, user_id, created_at, expires_at) VALUES ($1, $2, $3, $4)`,
		id, userID, created, expires)
	return err
}

func (s *pgStore) ConsumePasswordReset(ctx context.Context, id string, now time.Time) (string, error) {
	var userID string
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `DELETE FROM fb_password_resets WHERE id = $1 AND expires_at > $2 RETURNING user_id`, id, now).
			Scan(&userID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM fb_password_resets WHERE user_id = $1`, userID)
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	return userID, err
}

func (s *pgStore) Audit(ctx context.Context, userID, action string, meta ClientMeta) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO "AuditLog" ("id", "userId", "action", "ipAddress", "userAgent", "createdAt")
		VALUES ($1, $2, $3::"AuditAction", NULLIF($4, ''), NULLIF($5, ''), `+utcNow+`)`,
		ids.New(), userID, action, meta.IP, meta.UserAgent)
	return err
}
