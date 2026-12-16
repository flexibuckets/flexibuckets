package auth_test

// Integration tests against a real, throwaway Postgres database.
// Set FB_TEST_DATABASE_URL to run them, e.g.
//
//	docker run --rm -d -p 55432:5432 -e POSTGRES_PASSWORD=test postgres:16
//	FB_TEST_DATABASE_URL=postgres://postgres:test@localhost:55432/postgres?sslmode=disable go test ./...
//
// The tests drop and recreate the public schema: never point them at a
// database you care about.

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/flexibuckets/flexibuckets/server/internal/auth"
	"github.com/flexibuckets/flexibuckets/server/internal/crypto"
	"github.com/flexibuckets/flexibuckets/server/internal/db"
	"github.com/jackc/pgx/v5/pgxpool"
)

func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv("FB_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("FB_TEST_DATABASE_URL not set; skipping Postgres integration test")
	}
	ctx := context.Background()
	pool, err := db.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := pool.Exec(ctx, `DROP SCHEMA public CASCADE; CREATE SCHEMA public`); err != nil {
		t.Fatal(err)
	}
	return pool
}

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

func TestMigrateFreshAndIdempotent(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	if err := db.Migrate(ctx, pool, quiet); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx, pool, quiet); err != nil {
		t.Fatalf("second run: %v", err)
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM fb_schema_migrations`).Scan(&n); err != nil || n < 2 {
		t.Fatalf("migrations recorded = %d, %v", n, err)
	}
}

// An existing v1 database has the tables but no fb_schema_migrations: the
// baseline must be skipped, and later migrations applied.
func TestMigrateExistingV1Database(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	if err := db.Migrate(ctx, pool, quiet); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `DROP TABLE fb_schema_migrations; DROP TABLE auth_sessions;
		INSERT INTO "User" ("id", "email", "password", "updatedAt") VALUES ('v1', 'old@example.com', 'x', now())`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx, pool, quiet); err != nil {
		t.Fatalf("migrate over v1 schema: %v", err)
	}
	var users int
	var hasSessions bool
	if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM "User"), to_regclass('auth_sessions') IS NOT NULL`).Scan(&users, &hasSessions); err != nil {
		t.Fatal(err)
	}
	if users != 1 || !hasSessions {
		t.Fatalf("users=%d hasSessions=%v; v1 data must be kept and new tables added", users, hasSessions)
	}
}

func TestPGStoreAuthFlow(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	if err := db.Migrate(ctx, pool, quiet); err != nil {
		t.Fatal(err)
	}
	store := auth.NewPGStore(pool)
	svc := auth.NewService(store, auth.Options{Logger: quiet})
	meta := auth.ClientMeta{IP: "192.0.2.1", UserAgent: "test"}

	// Concurrent first-run signups: exactly one admin.
	var wg sync.WaitGroup
	results := make([]auth.User, 4)
	errs := make([]error, 4)
	for i := range results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i], errs[i] = svc.Register(ctx, "user"+string(rune('a'+i))+"@example.com", "password-123", "", meta)
		}(i)
	}
	wg.Wait()
	admins, created := 0, 0
	var admin auth.User
	for i, u := range results {
		if errs[i] == nil {
			created++
			if u.IsAdmin {
				admins++
				admin = u
			}
		} else if !errors.Is(errs[i], auth.ErrSignupsOff) {
			t.Fatalf("register: %v", errs[i])
		}
	}
	if admins != 1 || created != 1 {
		t.Fatalf("admins=%d created=%d, want 1 and 1 (signups are off after the first user)", admins, created)
	}

	if _, err := svc.Register(ctx, "USER"+admin.Email[4:], "password-123", "", meta); !errors.Is(err, auth.ErrSignupsOff) {
		t.Fatalf("got %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO "settings" ("id", "allowSignups", "updatedAt") VALUES ('current', true, now())`); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Register(ctx, "USER"+admin.Email[4:], "password-123", "", meta); !errors.Is(err, auth.ErrEmailTaken) {
		t.Fatalf("case-insensitive duplicate: got %v", err)
	}

	u, token, err := svc.Login(ctx, admin.Email, "password-123", meta)
	if err != nil || u.ID != admin.ID {
		t.Fatalf("login: %v", err)
	}
	if got, err := svc.UserForSession(ctx, token); err != nil || got.ID != admin.ID {
		t.Fatalf("session lookup: %v", err)
	}
	if err := svc.Logout(ctx, token); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.UserForSession(ctx, token); !errors.Is(err, auth.ErrNotFound) {
		t.Fatalf("after logout: %v", err)
	}

	// v1 API key row.
	key := "flex_integration_key_0123456789abcdef"
	if _, err := pool.Exec(ctx, `INSERT INTO "ApiKey" ("id", "name", "hashedKey", "userId") VALUES ('k1', 'ci', $1, $2)`,
		crypto.HashAPIKey(key), admin.ID); err != nil {
		t.Fatal(err)
	}
	if got, k, err := svc.UserForAPIKey(ctx, key); err != nil || got.ID != admin.ID || k.ID != "k1" || k.ReadOnly {
		t.Fatalf("api key: %v", err)
	}
	var lastUsed *time.Time
	if err := pool.QueryRow(ctx, `SELECT "lastUsedAt" FROM "ApiKey" WHERE "id" = 'k1'`).Scan(&lastUsed); err != nil || lastUsed == nil {
		t.Fatalf("lastUsedAt not recorded: %v", err)
	}

	var audits int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM "AuditLog" WHERE "userId" = $1 AND "action" IN ('USER_SIGNUP', 'USER_SIGNIN')`, admin.ID).Scan(&audits); err != nil || audits != 2 {
		t.Fatalf("audit rows = %d, %v", audits, err)
	}

	n, err := store.DeleteExpiredSessions(ctx, time.Now().Add(365*24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	_ = n
}
