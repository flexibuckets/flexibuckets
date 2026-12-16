package webhooks

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/flexibuckets/flexibuckets/server/internal/audit"
	"github.com/flexibuckets/flexibuckets/server/internal/ids"
)

// Retry delays after each failed attempt: six attempts over about 9 hours.
var backoff = []time.Duration{time.Minute, 5 * time.Minute, 30 * time.Minute, 2 * time.Hour, 6 * time.Hour}

var maxAttempts = len(backoff) + 1

const (
	batch       = 20
	parallel    = 8
	claimLease  = 2 * time.Minute // longer than any request may take
	pollEvery   = 5 * time.Second
	sweepEvery  = time.Hour
	maxRespRead = 64 << 10
)

// Tap returns an audit logger that also queues webhook deliveries for the
// actions people can subscribe to. Webhooks belong to the person who did
// the thing, as in v1 (for public uploads: the link's maker).
func Tap(inner audit.Logger, s *Service) audit.Logger { return tap{inner, s} }

type tap struct {
	inner audit.Logger
	s     *Service
}

func (t tap) Log(ctx context.Context, e audit.Entry) {
	t.inner.Log(ctx, e)
	if isEvent(e.Action) && e.UserID != "" {
		t.s.enqueue(context.WithoutCancel(ctx), e)
	}
}

func orNull(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func (s *Service) enqueue(ctx context.Context, e audit.Entry) {
	now := s.now().UTC()
	var details any
	if e.Details != nil {
		details = e.Details
	}
	data, err := json.Marshal(map[string]any{"action": e.Action, "resourceType": orNull(e.ResourceType),
		"resourceId": orNull(e.ResourceID), "resourceName": orNull(e.ResourceName), "details": details, "timestamp": now})
	if err != nil {
		s.log.Error("webhook payload", "err", err)
		return
	}
	tag, err := s.pool.Exec(ctx, `INSERT INTO fb_webhook_deliveries (id, webhook_id, event, data, next_attempt_at, created_at)
		SELECT 'd' || replace(gen_random_uuid()::text, '-', ''), "id", $2::text, $3::jsonb, $4, $4
		FROM "Webhook" WHERE "userId" = $1 AND "enabled" AND $2::text::"WebhookEvent" = ANY("events")`,
		e.UserID, e.Action, data, now)
	if err != nil {
		s.log.Error("webhook enqueue failed", "action", e.Action, "err", err)
		return
	}
	if tag.RowsAffected() > 0 {
		s.nudge()
	}
}

func (s *Service) nudge() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Run delivers queued webhooks until ctx is done.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(pollEvery)
	defer t.Stop()
	lastSweep := time.Time{}
	for {
		if _, err := s.RunOnce(ctx); err != nil && ctx.Err() == nil {
			s.log.Warn("webhook delivery round failed", "err", err)
		}
		if time.Since(lastSweep) >= sweepEvery {
			if err := s.Sweep(ctx); err != nil && ctx.Err() == nil {
				s.log.Warn("webhook log sweep failed", "err", err)
			}
			lastSweep = time.Now()
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-s.wake:
		}
	}
}

type job struct {
	id, webhookID, event, url, secret string
	data                              json.RawMessage
	attempts                          int
	enabled                           bool
}

// RunOnce sends the deliveries that are due, up to a batch, and reports
// how many it handled.
func (s *Service) RunOnce(ctx context.Context) (int, error) {
	now := s.now().UTC()
	rows, err := s.pool.Query(ctx, `UPDATE fb_webhook_deliveries d SET locked_until = $2, attempts = d.attempts + 1
		FROM "Webhook" w
		WHERE w."id" = d.webhook_id AND d.id IN (
			SELECT id FROM fb_webhook_deliveries
			WHERE status = 'pending' AND next_attempt_at <= $1 AND (locked_until IS NULL OR locked_until < $1)
			ORDER BY next_attempt_at LIMIT `+strconv.Itoa(batch)+` FOR UPDATE SKIP LOCKED)
		RETURNING d.id, d.webhook_id, d.event, d.data, d.attempts, w."url", w."secret", w."enabled"`, now, now.Add(claimLease))
	if err != nil {
		return 0, err
	}
	jobs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (job, error) {
		var j job
		return j, r.Scan(&j.id, &j.webhookID, &j.event, &j.data, &j.attempts, &j.url, &j.secret, &j.enabled)
	})
	if err != nil {
		return 0, err
	}
	sem := make(chan struct{}, parallel)
	var wg sync.WaitGroup
	for _, j := range jobs {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			s.deliver(ctx, j)
		}()
	}
	wg.Wait()
	return len(jobs), nil
}

func (s *Service) deliver(ctx context.Context, j job) {
	ctx = context.WithoutCancel(ctx) // finish the bookkeeping even when shutting down
	if !j.enabled {
		_, _ = s.pool.Exec(ctx, `UPDATE fb_webhook_deliveries SET status = 'cancelled', locked_until = NULL WHERE id = $1 AND status = 'pending'`, j.id)
		return
	}
	secret, err := s.openSecret(j.secret)
	var status int
	if err == nil {
		status, err = s.send(ctx, j.url, secret, j.id, j.event, j.data)
	}
	now := s.now().UTC()
	if err == nil {
		if _, err := s.pool.Exec(ctx, `UPDATE fb_webhook_deliveries SET status = 'delivered', delivered_at = $2, last_status = $3,
				last_error = NULL, locked_until = NULL WHERE id = $1 AND status = 'pending'`, j.id, now, status); err != nil {
			s.log.Error("webhook bookkeeping", "err", err)
		}
		if _, err := s.pool.Exec(ctx, `UPDATE "Webhook" SET "lastTriggeredAt" = `+utcNow+`, "failureCount" = 0 WHERE "id" = $1`, j.webhookID); err != nil {
			s.log.Error("webhook bookkeeping", "err", err)
		}
		return
	}
	msg := describe(err)
	var st any
	if status != 0 {
		st = status
	}
	if j.attempts < maxAttempts {
		_, err := s.pool.Exec(ctx, `UPDATE fb_webhook_deliveries SET next_attempt_at = $2, last_status = $3, last_error = $4, locked_until = NULL
			WHERE id = $1 AND status = 'pending'`, j.id, now.Add(backoff[j.attempts-1]), st, msg)
		if err != nil {
			s.log.Error("webhook bookkeeping", "err", err)
		}
		return
	}
	// Out of attempts. The webhook row is locked first, so two deliveries
	// failing together queue up here instead of deadlocking over each
	// other's rows when one turns the webhook off.
	turnedOff := false
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var fails int
		if err := tx.QueryRow(ctx, `SELECT "failureCount" FROM "Webhook" WHERE "id" = $1 FOR UPDATE`, j.webhookID).Scan(&fails); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE fb_webhook_deliveries SET status = 'failed', last_status = $2, last_error = $3, locked_until = NULL
			WHERE id = $1 AND status = 'pending'`, j.id, st, msg)
		if err != nil || tag.RowsAffected() == 0 {
			return err // cancelled meanwhile: not counted
		}
		var enabled bool
		if err := tx.QueryRow(ctx, `UPDATE "Webhook" SET "failureCount" = "failureCount" + 1,
				"enabled" = "enabled" AND "failureCount" + 1 < $2
			WHERE "id" = $1 RETURNING "failureCount", "enabled"`, j.webhookID, disableAfter).Scan(&fails, &enabled); err != nil {
			return err
		}
		if !enabled && fails == disableAfter {
			turnedOff = true
			return cancelPending(ctx, tx, j.webhookID)
		}
		return nil
	})
	if err != nil {
		s.log.Error("webhook bookkeeping", "err", err)
	} else if turnedOff {
		s.log.Warn("webhook turned off after repeated failures", "webhook", j.webhookID, "failures", disableAfter)
	}
}

// send makes one signed POST. Only a 2xx answer counts as delivered.
func (s *Service) send(ctx context.Context, url, secret, id, event string, data json.RawMessage) (int, error) {
	now := s.now()
	body, err := json.Marshal(map[string]any{"id": id, "event": event, "timestamp": now.UnixMilli(), "data": data})
	if err != nil {
		return 0, err
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "FlexiBuckets-Webhooks/2")
	req.Header.Set("X-FlexiBuckets-Event", event)
	req.Header.Set("X-FlexiBuckets-Delivery", id)
	req.Header.Set("X-FlexiBuckets-Timestamp", strconv.FormatInt(now.UnixMilli(), 10))
	req.Header.Set("X-FlexiBuckets-Signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	resp, err := s.client.Do(req)
	if err != nil {
		return 0, err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxRespRead))
	resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return resp.StatusCode, errors.New("answered " + strconv.Itoa(resp.StatusCode) + " " + http.StatusText(resp.StatusCode))
	}
	return resp.StatusCode, nil
}

// Sweep drops delivery log entries older than 30 days.
func (s *Service) Sweep(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM fb_webhook_deliveries WHERE status <> 'pending' AND created_at < $1`, s.now().Add(-keepLog))
	return err
}

// ---- test, log, redeliver ----

type TestResult struct {
	Success bool   `json:"success"`
	Status  int    `json:"status,omitempty"`
	Error   string `json:"error,omitempty"`
}

// Test sends a "test" event right away, outside the queue, and reports
// what the receiver answered.
func (s *Service) Test(ctx context.Context, act Actor, id string) (TestResult, error) {
	var url, stored string
	err := s.pool.QueryRow(ctx, `SELECT "url", "secret" FROM "Webhook" WHERE "id" = $1 AND "userId" = $2`, id, act.UserID).Scan(&url, &stored)
	if errors.Is(err, pgx.ErrNoRows) {
		return TestResult{}, ErrNotFound
	}
	if err != nil {
		return TestResult{}, err
	}
	secret, err := s.openSecret(stored)
	if err != nil {
		return TestResult{}, err
	}
	data, _ := json.Marshal(map[string]any{"message": "Test webhook from FlexiBuckets"})
	status, err := s.send(ctx, url, secret, "test_"+ids.New(), "test", data)
	if err != nil {
		return TestResult{Status: status, Error: describe(err)}, nil
	}
	return TestResult{Success: true, Status: status}, nil
}

type Delivery struct {
	ID            string          `json:"id"`
	Event         string          `json:"event"`
	Status        string          `json:"status"`
	Attempts      int             `json:"attempts"`
	LastStatus    *int            `json:"lastStatus"`
	LastError     *string         `json:"lastError"`
	NextAttemptAt *time.Time      `json:"nextAttemptAt,omitempty"`
	CreatedAt     time.Time       `json:"createdAt"`
	DeliveredAt   *time.Time      `json:"deliveredAt"`
	Data          json.RawMessage `json:"data"`
}

const deliveryCols = `id, event, status, attempts, last_status, last_error, next_attempt_at, created_at, delivered_at, data`

func scanDelivery(r pgx.Row) (Delivery, error) {
	var d Delivery
	var next time.Time
	err := r.Scan(&d.ID, &d.Event, &d.Status, &d.Attempts, &d.LastStatus, &d.LastError, &next, &d.CreatedAt, &d.DeliveredAt, &d.Data)
	if errors.Is(err, pgx.ErrNoRows) {
		return Delivery{}, ErrNotFound
	}
	if d.Status == "pending" {
		next = next.UTC()
		d.NextAttemptAt = &next
	}
	d.CreatedAt = d.CreatedAt.UTC()
	if d.DeliveredAt != nil {
		t := d.DeliveredAt.UTC()
		d.DeliveredAt = &t
	}
	return d, err
}

// Deliveries lists a webhook's latest deliveries, newest first.
func (s *Service) Deliveries(ctx context.Context, act Actor, id string) ([]Delivery, error) {
	if _, err := s.get(ctx, act.UserID, id); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT `+deliveryCols+` FROM fb_webhook_deliveries WHERE webhook_id = $1
		ORDER BY created_at DESC, id LIMIT 100`, id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Delivery, error) { return scanDelivery(r) })
}

// Redeliver queues a fresh copy of a past delivery, with a new id.
func (s *Service) Redeliver(ctx context.Context, act Actor, id, deliveryID string) (Delivery, error) {
	w, err := s.get(ctx, act.UserID, id)
	if err != nil {
		return Delivery{}, err
	}
	if !w.Enabled {
		return Delivery{}, &ValidationError{Msg: "Turn the webhook on first."}
	}
	now := s.now().UTC()
	d, err := scanDelivery(s.pool.QueryRow(ctx, `INSERT INTO fb_webhook_deliveries (id, webhook_id, event, data, next_attempt_at, created_at)
		SELECT 'd' || replace(gen_random_uuid()::text, '-', ''), webhook_id, event, data, $3, $3
		FROM fb_webhook_deliveries WHERE id = $1 AND webhook_id = $2
		RETURNING `+deliveryCols, deliveryID, id, now))
	if err != nil {
		return Delivery{}, err
	}
	s.nudge()
	return d, nil
}
