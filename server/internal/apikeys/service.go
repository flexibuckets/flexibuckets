// Package apikeys lets people create, name, rotate and revoke the API keys
// scripts and the v1 API use. Keys keep v1's format ("flex_" + 32
// characters) and storage (sha256 hex in "ApiKey"."hashedKey"), so keys
// made by v1 keep working and show up here. A key is shown once, when it is
// made or regenerated.
package apikeys

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/flexibuckets/flexibuckets/server/internal/audit"
	"github.com/flexibuckets/flexibuckets/server/internal/crypto"
	"github.com/flexibuckets/flexibuckets/server/internal/ids"
)

var (
	ErrNotFound = errors.New("apikeys: not found")
	ErrTooMany  = errors.New("apikeys: too many keys")
)

type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

// MaxKeysPerUser keeps a runaway script from piling up keys.
const MaxKeysPerUser = 50

const utcNow = `(now() AT TIME ZONE 'UTC')`

type Actor struct {
	UserID    string
	IP        string
	UserAgent string
}

// Key is a key's listing. Hint is the end of the key ("flex_…a1B2"); keys
// made by v1 have none.
type Key struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Hint       string     `json:"hint,omitempty"`
	ReadOnly   bool       `json:"readOnly"`
	ExpiresAt  *time.Time `json:"expiresAt"`
	Expired    bool       `json:"expired"`
	CreatedAt  time.Time  `json:"createdAt"`
	LastUsedAt *time.Time `json:"lastUsedAt"`
}

// NewKey is a key with its secret, returned only when it is made.
type NewKey struct {
	Key
	Secret string `json:"key"`
}

type Input struct {
	Name     *string `json:"name"`
	ReadOnly *bool   `json:"readOnly"`
	// ExpiresAt: null means never. Absent: never when creating, unchanged
	// when updating.
	ExpiresAt OptionalTime `json:"expiresAt"`
}

// OptionalTime tells an absent field from null.
type OptionalTime struct {
	Set   bool
	Value *time.Time
}

func (o *OptionalTime) UnmarshalJSON(b []byte) error {
	o.Set = true
	if string(b) == "null" {
		o.Value = nil
		return nil
	}
	var t time.Time
	if err := json.Unmarshal(b, &t); err != nil {
		return err
	}
	o.Value = &t
	return nil
}

type Options struct {
	Audit  audit.Logger
	Logger *slog.Logger
	Now    func() time.Time
}

type Service struct {
	pool  *pgxpool.Pool
	audit audit.Logger
	log   *slog.Logger
	now   func() time.Time
}

func NewService(pool *pgxpool.Pool, o Options) *Service {
	if o.Audit == nil {
		o.Audit = audit.Nop{}
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	return &Service{pool: pool, audit: o.Audit, log: o.Logger, now: o.Now}
}

const keyAlphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"

// newSecret makes "flex_" + 32 random base62 characters (about 190 bits).
func newSecret() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	out := make([]byte, 0, 37)
	out = append(out, "flex_"...)
	for _, c := range b {
		// Bytes of 248 and up are redrawn so each character is uniform
		// (248 = 4×62).
		for c >= 248 {
			var one [1]byte
			if _, err := rand.Read(one[:]); err != nil {
				panic(err)
			}
			c = one[0]
		}
		out = append(out, keyAlphabet[int(c)%62])
	}
	return string(out)
}

func hintOf(secret string) string { return "flex_…" + secret[len(secret)-4:] }

func cleanName(n string) (string, error) {
	n = strings.TrimSpace(n)
	switch {
	case n == "":
		return "", &ValidationError{Msg: "Give the key a name."}
	case utf8.RuneCountInString(n) > 100:
		return "", &ValidationError{Msg: "Key names can be 100 characters at most."}
	}
	return n, nil
}

const keyCols = `"id", "name", COALESCE("hint", ''), "readOnly", "expiresAt", "createdAt", "lastUsedAt"`

func (s *Service) scan(r pgx.Row) (Key, error) {
	var k Key
	err := r.Scan(&k.ID, &k.Name, &k.Hint, &k.ReadOnly, &k.ExpiresAt, &k.CreatedAt, &k.LastUsedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Key{}, ErrNotFound
	}
	if err != nil {
		return Key{}, err
	}
	k.CreatedAt = k.CreatedAt.UTC()
	if k.ExpiresAt != nil {
		t := k.ExpiresAt.UTC()
		k.ExpiresAt = &t
		k.Expired = !s.now().Before(t)
	}
	if k.LastUsedAt != nil {
		t := k.LastUsedAt.UTC()
		k.LastUsedAt = &t
	}
	return k, nil
}

// List returns the user's keys, newest first.
func (s *Service) List(ctx context.Context, userID string) ([]Key, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+keyCols+` FROM "ApiKey" WHERE "userId" = $1 ORDER BY "createdAt" DESC, "id"`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Key{}
	for rows.Next() {
		k, err := s.scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

func (s *Service) get(ctx context.Context, userID, id string) (Key, error) {
	return s.scan(s.pool.QueryRow(ctx, `SELECT `+keyCols+` FROM "ApiKey" WHERE "id" = $1 AND "userId" = $2`, id, userID))
}

func (s *Service) checkExpiry(t *time.Time) error {
	if t != nil && !t.After(s.now()) {
		return &ValidationError{Msg: "The expiry must be in the future."}
	}
	return nil
}

// Create makes a key. Its secret is in the result and nowhere else.
func (s *Service) Create(ctx context.Context, act Actor, in Input) (NewKey, error) {
	if in.Name == nil {
		return NewKey{}, &ValidationError{Msg: "Give the key a name."}
	}
	name, err := cleanName(*in.Name)
	if err != nil {
		return NewKey{}, err
	}
	if err := s.checkExpiry(in.ExpiresAt.Value); err != nil {
		return NewKey{}, err
	}
	readOnly := in.ReadOnly != nil && *in.ReadOnly
	secret, id := newSecret(), ids.New()

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return NewKey{}, err
	}
	defer tx.Rollback(ctx)
	// Lock the user's row so two creates can't both slip under the cap.
	if _, err := tx.Exec(ctx, `SELECT 1 FROM "User" WHERE "id" = $1 FOR UPDATE`, act.UserID); err != nil {
		return NewKey{}, err
	}
	var n int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM "ApiKey" WHERE "userId" = $1`, act.UserID).Scan(&n); err != nil {
		return NewKey{}, err
	}
	if n >= MaxKeysPerUser {
		return NewKey{}, ErrTooMany
	}
	if _, err := tx.Exec(ctx, `INSERT INTO "ApiKey" ("id", "name", "hashedKey", "userId", "readOnly", "expiresAt", "hint", "createdAt")
		VALUES ($1, $2, $3, $4, $5, $6, $7, `+utcNow+`)`,
		id, name, crypto.HashAPIKey(secret), act.UserID, readOnly, in.ExpiresAt.Value, hintOf(secret)); err != nil {
		return NewKey{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return NewKey{}, err
	}
	k, err := s.get(ctx, act.UserID, id)
	if err != nil {
		return NewKey{}, err
	}
	s.log.Info("api key created", "user", act.UserID, "key", id)
	s.audit.Log(ctx, s.entry(act, "API_KEY_CREATE", k, map[string]any{"readOnly": k.ReadOnly, "expiresAt": k.ExpiresAt}))
	return NewKey{Key: k, Secret: secret}, nil
}

// Update renames a key or changes its expiry. Whether a key is read-only
// is fixed when it is made: widening a key someone already holds would
// grant them more than was handed out.
func (s *Service) Update(ctx context.Context, act Actor, id string, in Input) (Key, error) {
	k, err := s.get(ctx, act.UserID, id)
	if err != nil {
		return Key{}, err
	}
	if in.ReadOnly != nil && *in.ReadOnly != k.ReadOnly {
		return Key{}, &ValidationError{Msg: "A key's access can't change; make a new key instead."}
	}
	name, expires := k.Name, k.ExpiresAt
	if in.Name != nil {
		if name, err = cleanName(*in.Name); err != nil {
			return Key{}, err
		}
	}
	if in.ExpiresAt.Set {
		if err := s.checkExpiry(in.ExpiresAt.Value); err != nil {
			return Key{}, err
		}
		expires = in.ExpiresAt.Value
	}
	if _, err := s.pool.Exec(ctx, `UPDATE "ApiKey" SET "name" = $3, "expiresAt" = $4 WHERE "id" = $1 AND "userId" = $2`,
		id, act.UserID, name, expires); err != nil {
		return Key{}, err
	}
	out, err := s.get(ctx, act.UserID, id)
	if err != nil {
		return Key{}, err
	}
	s.audit.Log(ctx, s.entry(act, "API_KEY_UPDATE", out, map[string]any{"from": k.Name, "expiresAt": out.ExpiresAt}))
	return out, nil
}

// Regenerate replaces a key's secret: the old one stops working at once.
func (s *Service) Regenerate(ctx context.Context, act Actor, id string) (NewKey, error) {
	secret := newSecret()
	tag, err := s.pool.Exec(ctx, `UPDATE "ApiKey" SET "hashedKey" = $3, "hint" = $4, "lastUsedAt" = NULL
		WHERE "id" = $1 AND "userId" = $2`, id, act.UserID, crypto.HashAPIKey(secret), hintOf(secret))
	if err != nil {
		return NewKey{}, err
	}
	if tag.RowsAffected() == 0 {
		return NewKey{}, ErrNotFound
	}
	k, err := s.get(ctx, act.UserID, id)
	if err != nil {
		return NewKey{}, err
	}
	s.audit.Log(ctx, s.entry(act, "API_KEY_REGENERATE", k, nil))
	return NewKey{Key: k, Secret: secret}, nil
}

// Delete revokes a key.
func (s *Service) Delete(ctx context.Context, act Actor, id string) error {
	var name string
	err := s.pool.QueryRow(ctx, `DELETE FROM "ApiKey" WHERE "id" = $1 AND "userId" = $2 RETURNING "name"`, id, act.UserID).Scan(&name)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	s.audit.Log(ctx, s.entry(act, "API_KEY_DELETE", Key{ID: id, Name: name}, nil))
	return nil
}

func (s *Service) entry(act Actor, action string, k Key, details map[string]any) audit.Entry {
	return audit.Entry{UserID: act.UserID, Action: action, ResourceType: "apiKey", ResourceID: k.ID, ResourceName: k.Name,
		Details: details, IP: act.IP, UserAgent: act.UserAgent}
}
