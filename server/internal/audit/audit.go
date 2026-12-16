// Package audit writes rows to the v1 "AuditLog" table.
package audit

import (
	"context"
	"encoding/json"
	"log/slog"
	"unicode/utf8"

	"github.com/flexibuckets/flexibuckets/server/internal/ids"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Entry is one audit row. Action must be a value of the "AuditAction" enum.
type Entry struct {
	UserID       string
	Action       string
	ResourceType string
	ResourceID   string
	ResourceName string
	Details      map[string]any
	TeamID       string
	IP           string
	UserAgent    string
}

// Logger records audit entries. Failures are logged, never returned: an
// audit write must not undo the action it describes.
type Logger interface {
	Log(ctx context.Context, e Entry)
}

type pgLogger struct {
	pool *pgxpool.Pool
	log  *slog.Logger
}

func NewPG(pool *pgxpool.Pool, log *slog.Logger) Logger { return &pgLogger{pool: pool, log: log} }

func (l *pgLogger) Log(ctx context.Context, e Entry) {
	var details any
	if e.Details != nil {
		b, err := json.Marshal(e.Details)
		if err == nil {
			details = b
		}
	}
	_, err := l.pool.Exec(context.WithoutCancel(ctx), `INSERT INTO "AuditLog"
		("id", "userId", "action", "resourceType", "resourceId", "resourceName", "details", "ipAddress", "userAgent", "teamId", "createdAt")
		VALUES ($1, $2, $3::"AuditAction", NULLIF($4, ''), NULLIF($5, ''), NULLIF($6, ''), $7::jsonb, NULLIF($8, ''), NULLIF($9, ''), NULLIF($10, ''), (now() AT TIME ZONE 'UTC'))`,
		ids.New(), e.UserID, e.Action, e.ResourceType, e.ResourceID, e.ResourceName, details, e.IP, truncate(e.UserAgent, 512), e.TeamID)
	if err != nil {
		l.log.Error("audit log write failed", "action", e.Action, "err", err)
	}
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// Nop discards entries (tests).
type Nop struct{}

func (Nop) Log(context.Context, Entry) {}
