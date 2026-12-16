// Package webhooks sends signed HTTP POSTs to URLs people choose when
// things happen to their files, folders and buckets. It keeps v1's
// "Webhook" table, events and signature headers, so existing receivers
// keep working, and adds a queue with retries and a delivery log.
//
// A request carries:
//
//	X-FlexiBuckets-Event:     FILE_UPLOAD
//	X-FlexiBuckets-Delivery:  <delivery id> (new in v2; same on retries)
//	X-FlexiBuckets-Timestamp: <unix ms>
//	X-FlexiBuckets-Signature: sha256=<hex HMAC-SHA256 of the body, keyed by the secret>
//
// and the body {"id", "event", "timestamp", "data": {action, resourceType,
// resourceId, resourceName, details, timestamp}}.
package webhooks

import (
	"context"
	"crypto/rand"
	"errors"
	"log/slog"
	"net/http"
	"slices"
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
	ErrNotFound = errors.New("webhooks: not found")
	ErrTooMany  = errors.New("webhooks: too many webhooks")
)

type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

const (
	MaxPerUser = 25
	// After this many deliveries in a row run out of attempts, the webhook
	// is turned off.
	disableAfter = 5
	keepLog      = 30 * 24 * time.Hour
	utcNow       = `(now() AT TIME ZONE 'UTC')`
)

// Events are the "WebhookEvent" values, in the order the UI lists them.
// Each is also the audit action that triggers it.
var Events = []string{
	"FILE_UPLOAD", "FILE_DELETE", "FILE_TRASH", "FILE_RESTORE", "FILE_RENAME", "FILE_MOVE", "FILE_SHARE", "FILE_UNSHARE",
	"FOLDER_CREATE", "FOLDER_DELETE", "FOLDER_TRASH", "FOLDER_RESTORE", "FOLDER_RENAME", "FOLDER_MOVE", "FOLDER_SHARE",
	"FOLDER_UNSHARE", "BUCKET_ADD", "BUCKET_UPDATE", "BUCKET_DELETE", "PUBLIC_UPLOAD_RECEIVED", "SHARE_DOWNLOAD",
}

func isEvent(e string) bool { return slices.Contains(Events, e) }

type Actor struct {
	UserID    string
	IP        string
	UserAgent string
}

type Webhook struct {
	ID              string     `json:"id"`
	URL             string     `json:"url"`
	Events          []string   `json:"events"`
	Description     string     `json:"description"`
	Enabled         bool       `json:"enabled"`
	LastTriggeredAt *time.Time `json:"lastTriggeredAt"`
	FailureCount    int        `json:"failureCount"` // deliveries in a row that ran out of attempts
	CreatedAt       time.Time  `json:"createdAt"`
	UpdatedAt       time.Time  `json:"updatedAt"`
}

// WithSecret is a webhook with its signing secret, returned only when it
// is made or its secret is replaced.
type WithSecret struct {
	Webhook
	Secret string `json:"secret"`
}

type Input struct {
	URL         *string   `json:"url"`
	Events      *[]string `json:"events"`
	Description *string   `json:"description"`
	Enabled     *bool     `json:"enabled"`
}

type Options struct {
	Cipher       *crypto.Cipher
	Audit        audit.Logger
	Logger       *slog.Logger
	AllowPrivate bool
	Timeout      time.Duration // per request; default 10s like v1
	Now          func() time.Time
}

type Service struct {
	pool   *pgxpool.Pool
	cipher *crypto.Cipher
	audit  audit.Logger
	log    *slog.Logger
	o      Options
	now    func() time.Time
	wake   chan struct{}
	client *http.Client
}

func NewService(pool *pgxpool.Pool, o Options) *Service {
	if o.Audit == nil {
		o.Audit = audit.Nop{}
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.Timeout == 0 {
		o.Timeout = 10 * time.Second
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	return &Service{pool: pool, cipher: o.Cipher, audit: o.Audit, log: o.Logger, o: o, now: o.Now,
		wake: make(chan struct{}, 1), client: guardedClient(o.AllowPrivate, o.Timeout)}
}

const secretAlphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"

// newSecret makes "whsec_" + 32 random base62 characters, like v1's shape.
func newSecret() string {
	out := []byte("whsec_")
	var b [1]byte
	for len(out) < 38 {
		if _, err := rand.Read(b[:]); err != nil {
			panic(err)
		}
		if b[0] < 248 { // 4×62: keep characters uniform
			out = append(out, secretAlphabet[int(b[0])%62])
		}
	}
	return string(out)
}

// sealSecret encrypts a secret for storage. v1 stored them in plain text;
// openSecret reads both.
func (s *Service) sealSecret(secret string) (string, error) {
	if s.cipher == nil {
		return secret, nil
	}
	return s.cipher.Encrypt(secret)
}

func (s *Service) openSecret(stored string) (string, error) {
	if s.cipher == nil || !strings.HasPrefix(stored, crypto.Prefix) {
		return stored, nil
	}
	return s.cipher.Decrypt(stored)
}

// SealLegacySecrets encrypts secrets v1 left in plain text. It runs at
// start-up and is a no-op once done.
func (s *Service) SealLegacySecrets(ctx context.Context) error {
	if s.cipher == nil {
		return nil
	}
	rows, err := s.pool.Query(ctx, `SELECT "id", "secret" FROM "Webhook" WHERE "secret" NOT LIKE 'enc:%'`)
	if err != nil {
		return err
	}
	type row struct{ id, secret string }
	plain, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (row, error) {
		var x row
		return x, r.Scan(&x.id, &x.secret)
	})
	if err != nil {
		return err
	}
	for _, x := range plain {
		sealed, err := s.cipher.Encrypt(x.secret)
		if err != nil {
			return err
		}
		if _, err := s.pool.Exec(ctx, `UPDATE "Webhook" SET "secret" = $2 WHERE "id" = $1 AND "secret" = $3`, x.id, sealed, x.secret); err != nil {
			return err
		}
	}
	if len(plain) > 0 {
		s.log.Info("encrypted webhook secrets left by v1", "count", len(plain))
	}
	return nil
}

const hookCols = `"id", "url", "events"::text[], COALESCE("description", ''), "enabled", "lastTriggeredAt", "failureCount", "createdAt", "updatedAt"`

func scanHook(r pgx.Row) (Webhook, error) {
	var w Webhook
	err := r.Scan(&w.ID, &w.URL, &w.Events, &w.Description, &w.Enabled, &w.LastTriggeredAt, &w.FailureCount, &w.CreatedAt, &w.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Webhook{}, ErrNotFound
	}
	if w.Events == nil {
		w.Events = []string{}
	}
	w.CreatedAt, w.UpdatedAt = w.CreatedAt.UTC(), w.UpdatedAt.UTC()
	if w.LastTriggeredAt != nil {
		t := w.LastTriggeredAt.UTC()
		w.LastTriggeredAt = &t
	}
	return w, err
}

func (s *Service) List(ctx context.Context, userID string) ([]Webhook, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+hookCols+` FROM "Webhook" WHERE "userId" = $1 ORDER BY "createdAt" DESC, "id"`, userID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Webhook, error) { return scanHook(r) })
}

func (s *Service) get(ctx context.Context, userID, id string) (Webhook, error) {
	return scanHook(s.pool.QueryRow(ctx, `SELECT `+hookCols+` FROM "Webhook" WHERE "id" = $1 AND "userId" = $2`, id, userID))
}

func cleanEvents(in []string) ([]string, error) {
	var out []string
	for _, e := range in {
		e = strings.ToUpper(strings.TrimSpace(e))
		if !isEvent(e) {
			return nil, &ValidationError{Msg: "Unknown event " + e + "."}
		}
		if !slices.Contains(out, e) {
			out = append(out, e)
		}
	}
	if len(out) == 0 {
		return nil, &ValidationError{Msg: "Pick at least one event."}
	}
	return out, nil
}

func cleanDescription(d string) (string, error) {
	d = strings.TrimSpace(d)
	if utf8.RuneCountInString(d) > 500 {
		return "", &ValidationError{Msg: "Descriptions can be 500 characters at most."}
	}
	return d, nil
}

// Create adds a webhook. Its secret is in the result and nowhere else.
func (s *Service) Create(ctx context.Context, act Actor, in Input) (WithSecret, error) {
	if in.URL == nil || in.Events == nil {
		return WithSecret{}, &ValidationError{Msg: "A webhook needs a URL and at least one event."}
	}
	u, err := checkURL(*in.URL, s.o.AllowPrivate)
	if err != nil {
		return WithSecret{}, err
	}
	events, err := cleanEvents(*in.Events)
	if err != nil {
		return WithSecret{}, err
	}
	var desc string
	if in.Description != nil {
		if desc, err = cleanDescription(*in.Description); err != nil {
			return WithSecret{}, err
		}
	}
	enabled := in.Enabled == nil || *in.Enabled
	secret := newSecret()
	sealed, err := s.sealSecret(secret)
	if err != nil {
		return WithSecret{}, err
	}
	id := ids.New()
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT 1 FROM "User" WHERE "id" = $1 FOR UPDATE`, act.UserID); err != nil {
			return err
		}
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM "Webhook" WHERE "userId" = $1`, act.UserID).Scan(&n); err != nil {
			return err
		}
		if n >= MaxPerUser {
			return ErrTooMany
		}
		_, err := tx.Exec(ctx, `INSERT INTO "Webhook" ("id", "userId", "url", "secret", "events", "description", "enabled", "createdAt", "updatedAt")
			VALUES ($1, $2, $3, $4, $5::text[]::"WebhookEvent"[], NULLIF($6, ''), $7, `+utcNow+`, `+utcNow+`)`,
			id, act.UserID, u, sealed, events, desc, enabled)
		return err
	})
	if err != nil {
		return WithSecret{}, err
	}
	w, err := s.get(ctx, act.UserID, id)
	if err != nil {
		return WithSecret{}, err
	}
	s.audit.Log(ctx, s.entry(act, "WEBHOOK_CREATED", w, map[string]any{"url": w.URL, "events": w.Events}))
	return WithSecret{Webhook: w, Secret: secret}, nil
}

// Update changes a webhook's URL, events, description or whether it is on.
// Turning it back on clears its failure count.
func (s *Service) Update(ctx context.Context, act Actor, id string, in Input) (Webhook, error) {
	w, err := s.get(ctx, act.UserID, id)
	if err != nil {
		return Webhook{}, err
	}
	next := w
	if in.URL != nil {
		if next.URL, err = checkURL(*in.URL, s.o.AllowPrivate); err != nil {
			return Webhook{}, err
		}
	}
	if in.Events != nil {
		if next.Events, err = cleanEvents(*in.Events); err != nil {
			return Webhook{}, err
		}
	}
	if in.Description != nil {
		if next.Description, err = cleanDescription(*in.Description); err != nil {
			return Webhook{}, err
		}
	}
	if in.Enabled != nil {
		next.Enabled = *in.Enabled
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE "Webhook" SET "url" = $3, "events" = $4::text[]::"WebhookEvent"[], "description" = NULLIF($5, ''),
				"enabled" = $6, "failureCount" = CASE WHEN $6 AND NOT "enabled" THEN 0 ELSE "failureCount" END, "updatedAt" = `+utcNow+`
			WHERE "id" = $1 AND "userId" = $2`, id, act.UserID, next.URL, next.Events, next.Description, next.Enabled); err != nil {
			return err
		}
		if !next.Enabled {
			return cancelPending(ctx, tx, id)
		}
		return nil
	})
	if err != nil {
		return Webhook{}, err
	}
	out, err := s.get(ctx, act.UserID, id)
	if err != nil {
		return Webhook{}, err
	}
	s.audit.Log(ctx, s.entry(act, "WEBHOOK_UPDATED", out, map[string]any{"url": out.URL, "events": out.Events, "enabled": out.Enabled}))
	return out, nil
}

func cancelPending(ctx context.Context, tx pgx.Tx, webhookID string) error {
	_, err := tx.Exec(ctx, `UPDATE fb_webhook_deliveries SET status = 'cancelled', locked_until = NULL
		WHERE webhook_id = $1 AND status = 'pending'`, webhookID)
	return err
}

// RotateSecret replaces the signing secret. Deliveries signed from now on
// use the new one, retries included.
func (s *Service) RotateSecret(ctx context.Context, act Actor, id string) (WithSecret, error) {
	secret := newSecret()
	sealed, err := s.sealSecret(secret)
	if err != nil {
		return WithSecret{}, err
	}
	tag, err := s.pool.Exec(ctx, `UPDATE "Webhook" SET "secret" = $3, "updatedAt" = `+utcNow+` WHERE "id" = $1 AND "userId" = $2`,
		id, act.UserID, sealed)
	if err != nil {
		return WithSecret{}, err
	}
	if tag.RowsAffected() == 0 {
		return WithSecret{}, ErrNotFound
	}
	w, err := s.get(ctx, act.UserID, id)
	if err != nil {
		return WithSecret{}, err
	}
	s.audit.Log(ctx, s.entry(act, "WEBHOOK_UPDATED", w, map[string]any{"secretRotated": true}))
	return WithSecret{Webhook: w, Secret: secret}, nil
}

func (s *Service) Delete(ctx context.Context, act Actor, id string) error {
	var url string
	err := s.pool.QueryRow(ctx, `DELETE FROM "Webhook" WHERE "id" = $1 AND "userId" = $2 RETURNING "url"`, id, act.UserID).Scan(&url)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	s.audit.Log(ctx, s.entry(act, "WEBHOOK_DELETED", Webhook{ID: id, URL: url}, map[string]any{"url": url}))
	return nil
}

func (s *Service) entry(act Actor, action string, w Webhook, details map[string]any) audit.Entry {
	name := w.Description
	if name == "" {
		name = w.URL
	}
	return audit.Entry{UserID: act.UserID, Action: action, ResourceType: "webhook", ResourceID: w.ID, ResourceName: name,
		Details: details, IP: act.IP, UserAgent: act.UserAgent}
}
