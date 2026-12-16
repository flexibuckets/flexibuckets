// Package backup exports and imports an instance: accounts, buckets with
// their keys, settings, teams, webhooks, upload links, API keys, and (new
// in v2) the file and folder records and share links. The files themselves
// stay in the buckets. The file is encrypted with a keyword and uses v1's
// format and key names, so v1 backups import here and the v1 part of a v2
// backup imports into v1.
//
// Secrets are decrypted into the backup (protected by the keyword) and
// encrypted again with this server's ENCRYPTION_KEY on import, so a backup
// restores on a server with a different key.
package backup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/flexibuckets/flexibuckets/server/internal/audit"
	"github.com/flexibuckets/flexibuckets/server/internal/auth"
	"github.com/flexibuckets/flexibuckets/server/internal/crypto"
	"github.com/flexibuckets/flexibuckets/server/internal/httpx"
)

// payloadVersion 1 is v1's; 2 adds the tables after publicUploadLinks.
const payloadVersion = 2

// tables in import order (parents first). Keys are v1's payload names.
var tables = []struct{ key, table string }{
	{"users", "User"},
	{"s3Credentials", "S3Credential"},
	{"settings", "settings"},
	{"teams", "Team"},
	{"teamMembers", "TeamMember"},
	{"teamSharedBuckets", "TeamSharedBucket"},
	{"webhooks", "Webhook"},
	{"publicUploadLinks", "PublicUploadLink"},
	{"teamJoinRequests", "TeamJoinRequest"},
	{"apiKeys", "ApiKey"},
	{"folders", "Folder"},
	{"files", "File"},
	{"sharedFiles", "SharedFile"},
	{"sharedFolders", "SharedFolder"},
}

type Payload struct {
	Version    int                         `json:"version"`
	ExportedAt string                      `json:"exportedAt"`
	App        string                      `json:"app,omitempty"`
	Data       map[string][]map[string]any `json:"data"`
}

type Options struct {
	Cipher  *crypto.Cipher
	Version string
	Audit   audit.Logger
	Logger  *slog.Logger
	// OnImport runs after a successful import (to reload the domain).
	OnImport   func(context.Context)
	TrustProxy bool
}

type Service struct {
	pool *pgxpool.Pool
	o    Options
}

func NewService(pool *pgxpool.Pool, o Options) *Service {
	if o.Audit == nil {
		o.Audit = audit.Nop{}
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	return &Service{pool: pool, o: o}
}

type column struct{ name, typ string }

func columns(ctx context.Context, q interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, table string) ([]column, error) {
	rows, err := q.Query(ctx, `SELECT column_name, data_type FROM information_schema.columns
		WHERE table_schema = current_schema() AND table_name = $1 ORDER BY ordinal_position`, table)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (column, error) {
		var c column
		return c, r.Scan(&c.name, &c.typ)
	})
}

// Export reads every table into a payload, secrets decrypted.
func (s *Service) Export(ctx context.Context) (Payload, error) {
	p := Payload{Version: payloadVersion, ExportedAt: time.Now().UTC().Format(time.RFC3339Nano), App: s.o.Version, Data: map[string][]map[string]any{}}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return Payload{}, err
	}
	defer tx.Rollback(ctx)
	for _, t := range tables {
		cols, err := columns(ctx, tx, t.table)
		if err != nil {
			return Payload{}, err
		}
		var raw []byte
		if err := tx.QueryRow(ctx, `SELECT COALESCE(json_agg(row_to_json(t)), '[]') FROM `+pgx.Identifier{t.table}.Sanitize()+` t`).Scan(&raw); err != nil {
			return Payload{}, err
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		var rows []map[string]any
		if err := dec.Decode(&rows); err != nil {
			return Payload{}, err
		}
		for _, row := range rows {
			// Prisma (v1) writes times with a Z; Postgres leaves it off.
			for _, c := range cols {
				if v, ok := row[c.name].(string); ok && c.typ == "timestamp without time zone" && !strings.HasSuffix(v, "Z") {
					row[c.name] = v + "Z"
				}
			}
			if err := s.openSecrets(t.table, row); err != nil {
				return Payload{}, fmt.Errorf("%s %v: %w", t.table, row["id"], err)
			}
		}
		p.Data[t.key] = rows
	}
	return p, nil
}

func (s *Service) open(v any) (any, error) {
	str, ok := v.(string)
	if !ok || !crypto.IsEncrypted(str) || s.o.Cipher == nil {
		return v, nil
	}
	return s.o.Cipher.Decrypt(str)
}

func (s *Service) openSecrets(table string, row map[string]any) error {
	fields := map[string][]string{"S3Credential": {"accessKey", "secretKey"}, "Webhook": {"secret"}}[table]
	for _, f := range fields {
		v, err := s.open(row[f])
		if err != nil {
			return err
		}
		row[f] = v
	}
	if table == "settings" {
		for col, key := range map[string]string{"smtpConfig": "password", "resendConfig": "apiKey"} {
			if m, ok := row[col].(map[string]any); ok {
				v, err := s.open(m[key])
				if err != nil {
					return err
				}
				m[key] = v
			}
		}
	}
	return nil
}

// seal encrypts a secret from a backup. One still encrypted (made by a
// server with another key) can't be read here: it is dropped with a warning.
func (s *Service) seal(v any, what string, warn func(string)) any {
	str, ok := v.(string)
	if !ok || str == "" || s.o.Cipher == nil {
		return v
	}
	if crypto.IsEncrypted(str) {
		if _, err := s.o.Cipher.Decrypt(str); err == nil {
			return str
		}
		warn(what + " was encrypted with another ENCRYPTION_KEY and could not be restored; enter it again")
		return ""
	}
	out, err := s.o.Cipher.Encrypt(str)
	if err != nil {
		warn(what + ": " + err.Error())
		return ""
	}
	return out
}

func (s *Service) sealSecrets(table string, row map[string]any, warn func(string)) {
	switch table {
	case "S3Credential":
		ak, _ := row["accessKey"].(string)
		sk, _ := row["secretKey"].(string)
		if !crypto.IsEncrypted(ak) && !crypto.IsEncrypted(sk) {
			if b, _ := row["bucket"].(string); b != "" && ak != "" && sk != "" {
				row["credentialHash"] = crypto.CredentialHash(b, ak, sk)
			}
		}
		row["accessKey"] = s.seal(row["accessKey"], fmt.Sprintf("The access key of bucket %v", row["bucket"]), warn)
		row["secretKey"] = s.seal(row["secretKey"], fmt.Sprintf("The secret key of bucket %v", row["bucket"]), warn)
	case "Webhook":
		row["secret"] = s.seal(row["secret"], fmt.Sprintf("The secret of webhook %v", row["url"]), warn)
	case "settings":
		for col, key := range map[string]string{"smtpConfig": "password", "resendConfig": "apiKey"} {
			if m, ok := row[col].(map[string]any); ok {
				m[key] = s.seal(m[key], "The email "+key, warn)
			}
		}
	}
}

type Result struct {
	Counts   map[string]int `json:"counts"`
	Warnings []string       `json:"warnings"`
}

// ImportError is a backup that doesn't fit this instance (a clash on a
// unique value, a reference to a missing row).
type ImportError struct{ Msg string }

func (e *ImportError) Error() string { return e.Msg }

// Import merges a payload in one transaction: rows are matched by id and
// updated, others added; nothing is deleted. A user whose email exists here
// under another id takes the backup's id (so an admin who registered on a
// fresh server, then restores, keeps signing in, with the backup's
// password).
func (s *Service) Import(ctx context.Context, p Payload) (Result, error) {
	res := Result{Counts: map[string]int{}, Warnings: []string{}}
	warn := func(m string) { res.Warnings = append(res.Warnings, m) }
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return res, err
	}
	defer tx.Rollback(ctx)
	for _, u := range p.Data["users"] {
		id, _ := u["id"].(string)
		email, _ := u["email"].(string)
		if id == "" || email == "" {
			continue
		}
		if _, err := tx.Exec(ctx, `UPDATE "User" SET "id" = $1 WHERE lower("email") = lower($2) AND "id" <> $1
			AND NOT EXISTS (SELECT 1 FROM "User" WHERE "id" = $1)`, id, email); err != nil {
			return res, wrap(err)
		}
	}
	for _, t := range tables {
		rows := p.Data[t.key]
		if len(rows) == 0 {
			continue
		}
		cols, err := columns(ctx, tx, t.table)
		if err != nil {
			return res, err
		}
		have := map[string]bool{}
		for _, c := range cols {
			have[c.name] = true
		}
		// Rows are grouped by which columns they carry, so a column missing
		// from an older backup keeps this server's default.
		groups := map[string][]map[string]any{}
		var order []string
		for _, row := range rows {
			if id, _ := row["id"].(string); id == "" {
				return res, &ImportError{t.key + ": a row has no id"}
			}
			s.sealSecrets(t.table, row, warn)
			var keys []string
			for _, c := range cols {
				if _, ok := row[c.name]; ok {
					keys = append(keys, c.name)
				}
			}
			k := strings.Join(keys, ",")
			if _, ok := groups[k]; !ok {
				order = append(order, k)
			}
			groups[k] = append(groups[k], row)
		}
		for _, k := range order {
			keys := strings.Split(k, ",")
			quoted := make([]string, len(keys))
			var set []string
			for i, c := range keys {
				quoted[i] = pgx.Identifier{c}.Sanitize()
				if c != "id" {
					set = append(set, quoted[i]+" = EXCLUDED."+quoted[i])
				}
			}
			body, err := json.Marshal(groups[k])
			if err != nil {
				return res, err
			}
			table := pgx.Identifier{t.table}.Sanitize()
			conflict := "DO NOTHING"
			if len(set) > 0 {
				conflict = "DO UPDATE SET " + strings.Join(set, ", ")
			}
			if _, err := tx.Exec(ctx, `INSERT INTO `+table+` (`+strings.Join(quoted, ", ")+`) SELECT `+strings.Join(quoted, ", ")+
				` FROM json_populate_recordset(NULL::`+table+`, $1::json) ON CONFLICT ("id") `+conflict, string(body)); err != nil {
				return res, wrapIn(t.key, err)
			}
		}
		res.Counts[t.key] = len(rows)
	}
	if err := tx.Commit(ctx); err != nil {
		return res, wrap(err)
	}
	if s.o.OnImport != nil {
		s.o.OnImport(ctx)
	}
	return res, nil
}

func wrapIn(what string, err error) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && (pg.Code[:2] == "23" || pg.Code[:2] == "22") { // integrity or data errors
		return &ImportError{fmt.Sprintf("%s: %s", what, pg.Message+detail(pg))}
	}
	return err
}

func wrap(err error) error { return wrapIn("import", err) }

func detail(pg *pgconn.PgError) string {
	if pg.Detail == "" {
		return ""
	}
	return " (" + pg.Detail + ")"
}

// ---- HTTP ----

type Handler struct{ svc *Service }

func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

// Routes needs an admin with a session: a backup holds every account's
// password hash and every bucket's keys.
func (h *Handler) Routes(mux *http.ServeMux, requireAdmin func(http.Handler) http.Handler) {
	mux.Handle("POST /api/v2/admin/backup/export", requireAdmin(http.HandlerFunc(h.export)))
	mux.Handle("POST /api/v2/admin/backup/import", requireAdmin(http.HandlerFunc(h.importBackup)))
}

const minKeyword = 12

func (h *Handler) export(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Keyword string `json:"keyword"`
	}
	if !httpx.Decode(w, r, &in, 4<<10) {
		return
	}
	kw := strings.TrimSpace(in.Keyword)
	// No spaces, as v1 required, so the backup can still be imported there.
	if len(kw) < minKeyword || strings.ContainsAny(kw, " \t\r\n") {
		httpx.Error(w, http.StatusBadRequest, fmt.Sprintf("The keyword must be at least %d characters, without spaces", minKeyword))
		return
	}
	p, err := h.svc.Export(r.Context())
	if err != nil {
		h.fail(w, err)
		return
	}
	plain, err := json.Marshal(p)
	if err != nil {
		h.fail(w, err)
		return
	}
	enc, err := Encrypt(plain, kw)
	if err != nil {
		h.fail(w, err)
		return
	}
	counts := map[string]int{}
	for k, rows := range p.Data {
		counts[k] = len(rows)
	}
	h.audit(r, "BACKUP_EXPORT", counts)
	w.Header().Set("Cache-Control", "no-store")
	httpx.JSON(w, http.StatusOK, map[string]any{"backup": enc, "exportedAt": p.ExportedAt,
		"filename": "flexibuckets-" + time.Now().UTC().Format("2006-01-02") + ".flexibak", "counts": counts})
}

func (h *Handler) importBackup(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Keyword string `json:"keyword"`
		Backup  string `json:"backup"`
	}
	if !httpx.Decode(w, r, &in, 256<<20) {
		return
	}
	kw := strings.TrimSpace(in.Keyword)
	if kw == "" || strings.TrimSpace(in.Backup) == "" {
		httpx.Error(w, http.StatusBadRequest, "Give the backup and its keyword")
		return
	}
	plain, err := Decrypt(in.Backup, kw)
	if err != nil {
		if errors.Is(err, ErrNotBackup) || errors.Is(err, ErrKeyword) || strings.Contains(err.Error(), "newer version") {
			httpx.ErrorCode(w, http.StatusBadRequest, "invalid_backup", err.Error())
			return
		}
		h.fail(w, err)
		return
	}
	dec := json.NewDecoder(bytes.NewReader(plain))
	dec.UseNumber()
	var p Payload
	if err := dec.Decode(&p); err != nil || p.Data == nil {
		httpx.ErrorCode(w, http.StatusBadRequest, "invalid_backup", "The backup's contents are not valid")
		return
	}
	if p.Version > payloadVersion {
		httpx.ErrorCode(w, http.StatusBadRequest, "invalid_backup", "This backup was made by a newer version of FlexiBuckets")
		return
	}
	res, err := h.svc.Import(r.Context(), p)
	var ie *ImportError
	switch {
	case errors.As(err, &ie):
		httpx.ErrorCode(w, http.StatusConflict, "import_failed", "Nothing was imported: "+ie.Msg)
		return
	case err != nil:
		h.fail(w, err)
		return
	}
	h.audit(r, "BACKUP_IMPORT", res.Counts)
	httpx.JSON(w, http.StatusOK, map[string]any{"imported": res})
}

func (h *Handler) audit(r *http.Request, action string, counts map[string]int) {
	p, _ := auth.FromContext(r.Context())
	id := p.User.ID
	// An import may have moved this admin to their id from the backup.
	_ = h.svc.pool.QueryRow(r.Context(), `SELECT "id" FROM "User" WHERE lower("email") = lower($1)`, p.User.Email).Scan(&id)
	h.svc.o.Audit.Log(r.Context(), audit.Entry{UserID: id, Action: action, ResourceType: "backup",
		Details: map[string]any{"counts": counts}, IP: auth.ClientIP(r, h.svc.o.TrustProxy), UserAgent: r.UserAgent()})
}

func (h *Handler) fail(w http.ResponseWriter, err error) {
	h.svc.o.Logger.Error("backup", "err", err)
	httpx.Error(w, http.StatusInternalServerError, "Something went wrong")
}
