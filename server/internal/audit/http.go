package audit

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/flexibuckets/flexibuckets/server/internal/auth"
	"github.com/flexibuckets/flexibuckets/server/internal/httpx"
)

// Handler lists audit entries.
//
// Who sees what: your own entries; with teamId, a team owner or admin sees
// everyone's entries for that team (members still see only their own); an
// instance admin can ask for all=1 and filter by userId. IP address and user
// agent are shown only on your own entries and to instance admins.
type Handler struct {
	pool *pgxpool.Pool
	log  *slog.Logger
}

func NewHandler(pool *pgxpool.Pool, log *slog.Logger) *Handler {
	if log == nil {
		log = slog.Default()
	}
	return &Handler{pool: pool, log: log}
}

func (h *Handler) Routes(mux *http.ServeMux, requireUser func(http.Handler) http.Handler) {
	mux.Handle("GET /api/v2/audit-logs", requireUser(http.HandlerFunc(h.list)))
}

type Row struct {
	ID           string          `json:"id"`
	Action       string          `json:"action"`
	ResourceType *string         `json:"resourceType"`
	ResourceID   *string         `json:"resourceId"`
	ResourceName *string         `json:"resourceName"`
	Details      json.RawMessage `json:"details"`
	IP           *string         `json:"ipAddress,omitempty"`
	UserAgent    *string         `json:"userAgent,omitempty"`
	TeamID       *string         `json:"teamId"`
	CreatedAt    time.Time       `json:"createdAt"`
	User         struct {
		ID    string  `json:"id"`
		Email string  `json:"email"`
		Name  *string `json:"name"`
	} `json:"user"`
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	q := r.URL.Query()
	limit, offset := 50, 0
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			httpx.Error(w, http.StatusBadRequest, "limit must be a positive number")
			return
		}
		limit = min(n, 100)
	}
	if v := q.Get("offset"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 || n > 1_000_000 {
			httpx.Error(w, http.StatusBadRequest, "offset must be a number from 0")
			return
		}
		offset = n
	}
	var where []string
	var args []any
	add := func(cond string, v any) {
		args = append(args, v)
		where = append(where, strings.ReplaceAll(cond, "?", "$"+strconv.Itoa(len(args))))
	}
	all := q.Get("all") == "1" || q.Get("all") == "true"
	teamID := q.Get("teamId")
	switch {
	case all:
		if !p.User.IsAdmin {
			httpx.ErrorCode(w, http.StatusForbidden, "admin_required", "Only admins can see everyone's entries")
			return
		}
		if v := q.Get("userId"); v != "" {
			add(`a."userId" = ?`, v)
		}
	case teamID != "":
		var role string
		err := h.pool.QueryRow(r.Context(), `SELECT "role"::text FROM "TeamMember" WHERE "teamId" = $1 AND "userId" = $2`, teamID, p.User.ID).Scan(&role)
		if err != nil && err != pgx.ErrNoRows {
			h.fail(w, err)
			return
		}
		if role != "OWNER" && role != "ADMIN" && !p.User.IsAdmin {
			add(`a."userId" = ?`, p.User.ID)
		}
	default:
		add(`a."userId" = ?`, p.User.ID)
	}
	if teamID != "" {
		add(`a."teamId" = ?`, teamID)
	}
	if v := q.Get("action"); v != "" {
		add(`a."action"::text = ?`, strings.ToUpper(v))
	}
	if v := q.Get("resourceType"); v != "" {
		add(`a."resourceType" = ?`, v)
	}
	if v := q.Get("resourceId"); v != "" {
		add(`a."resourceId" = ?`, v)
	}
	for _, f := range []struct{ name, op string }{{"from", ">="}, {"to", "<="}, {"startDate", ">="}, {"endDate", "<="}} {
		v := q.Get(f.name)
		if v == "" {
			continue
		}
		t, dateOnly, err := parseTime(v)
		if err != nil {
			httpx.Error(w, http.StatusBadRequest, f.name+" must be a date (2026-01-31) or an RFC 3339 time")
			return
		}
		op := f.op
		if dateOnly && op == "<=" { // "to 2026-01-31" includes that day
			t, op = t.AddDate(0, 0, 1), "<"
		}
		add(`a."createdAt" `+op+` ?`, t.UTC())
	}
	cond := "true"
	if len(where) > 0 {
		cond = strings.Join(where, " AND ")
	}
	var total int64
	if err := h.pool.QueryRow(r.Context(), `SELECT count(*) FROM "AuditLog" a WHERE `+cond, args...).Scan(&total); err != nil {
		h.fail(w, err)
		return
	}
	rows, err := h.pool.Query(r.Context(), `SELECT a."id", a."action"::text, a."resourceType", a."resourceId", a."resourceName", a."details",
			a."ipAddress", a."userAgent", a."teamId", a."createdAt", u."id", u."email", u."name"
		FROM "AuditLog" a JOIN "User" u ON u."id" = a."userId"
		WHERE `+cond+` ORDER BY a."createdAt" DESC, a."id" DESC LIMIT `+strconv.Itoa(limit)+` OFFSET `+strconv.Itoa(offset), args...)
	if err != nil {
		h.fail(w, err)
		return
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Row, error) {
		var e Row
		var details []byte
		err := row.Scan(&e.ID, &e.Action, &e.ResourceType, &e.ResourceID, &e.ResourceName, &details, &e.IP, &e.UserAgent,
			&e.TeamID, &e.CreatedAt, &e.User.ID, &e.User.Email, &e.User.Name)
		if len(details) > 0 {
			e.Details = details
		} else {
			e.Details = json.RawMessage("null")
		}
		if e.User.ID != p.User.ID && !p.User.IsAdmin {
			e.IP, e.UserAgent = nil, nil
		}
		e.CreatedAt = e.CreatedAt.UTC()
		return e, err
	})
	if err != nil {
		h.fail(w, err)
		return
	}
	if out == nil {
		out = []Row{}
	}
	resp := map[string]any{"logs": out, "total": total, "limit": limit, "offset": offset}
	if next := offset + len(out); int64(next) < total {
		resp["nextOffset"] = next
	}
	httpx.JSON(w, http.StatusOK, resp)
}

func parseTime(v string) (time.Time, bool, error) {
	if t, err := time.Parse(time.RFC3339Nano, v); err == nil {
		return t, false, nil
	}
	t, err := time.Parse("2006-01-02", v)
	return t, true, err
}

func (h *Handler) fail(w http.ResponseWriter, err error) {
	h.log.Error("audit logs", "err", err)
	httpx.Error(w, http.StatusInternalServerError, "Something went wrong")
}
