// Package teams manages teams: people who share buckets. It uses v1's Team,
// TeamMember, TeamSharedBucket and TeamJoinRequest tables unchanged.
//
// Roles: one OWNER (who can delete the team or hand it over), ADMINs (who
// manage members, join requests, the invite code and the team's buckets)
// and MEMBERs. What a member can do inside a bucket is the bucket's team
// permission (read-only, read-write or full access), not their role.
//
// A bucket is shared with at most one team (v1's schema), and only by the
// person who connected it. v1 let any team admin attach any bucket by id.
package teams

import (
	"context"
	"crypto/rand"
	"errors"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/flexibuckets/flexibuckets/server/internal/audit"
	"github.com/flexibuckets/flexibuckets/server/internal/buckets"
	"github.com/flexibuckets/flexibuckets/server/internal/ids"
)

var (
	ErrNotFound  = errors.New("teams: not found")
	ErrForbidden = errors.New("teams: not allowed")
)

// ValidationError is a bad request the user can fix.
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

// ConflictError: the change clashes with the current state.
type ConflictError struct{ Code, Msg string }

func (e *ConflictError) Error() string { return e.Msg }

type Role string

const (
	Owner  Role = "OWNER"
	Admin  Role = "ADMIN"
	Member Role = "MEMBER"
)

func (r Role) manages() bool { return r == Owner || r == Admin }

type Actor = buckets.Actor

type Person struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email,omitempty"`
}

type Team struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Owner       Person    `json:"owner"`
	MyRole      Role      `json:"myRole"`
	Members     int       `json:"members"`
	Buckets     int       `json:"buckets"`
	CreatedAt   time.Time `json:"createdAt"`
}

type MemberView struct {
	Person
	Role     Role      `json:"role"`
	JoinedAt time.Time `json:"joinedAt"`
}

type BucketView struct {
	ID         string             `json:"id"`
	Name       string             `json:"name"` // name shown to the team
	Bucket     string             `json:"bucket"`
	Permission buckets.Permission `json:"permission"`
	Owner      Person             `json:"owner"`
	AddedBy    Person             `json:"addedBy"`
	AddedAt    time.Time          `json:"addedAt"`
}

type JoinRequest struct {
	ID        string    `json:"id"`
	User      Person    `json:"user"`
	CreatedAt time.Time `json:"createdAt"`
}

type Detail struct {
	Team
	MembersList []MemberView  `json:"memberList"`
	BucketsList []BucketView  `json:"bucketList"`
	InviteCode  *string       `json:"inviteCode,omitempty"` // admins only
	Requests    []JoinRequest `json:"requests,omitempty"`   // admins only
}

type Options struct {
	Audit  audit.Logger
	Logger *slog.Logger
}

type Service struct {
	pool  *pgxpool.Pool
	audit audit.Logger
	log   *slog.Logger
}

func NewService(pool *pgxpool.Pool, o Options) *Service {
	if o.Audit == nil {
		o.Audit = audit.Nop{}
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	return &Service{pool: pool, audit: o.Audit, log: o.Logger}
}

const utcNow = `(now() AT TIME ZONE 'UTC')`

type querier interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func isUnique(err error) bool {
	var pe *pgconn.PgError
	return errors.As(err, &pe) && pe.Code == "23505"
}

func (s *Service) entry(act Actor, teamID, action, name string, details map[string]any) audit.Entry {
	return audit.Entry{UserID: act.UserID, Action: action, ResourceType: "team", ResourceID: teamID, ResourceName: name,
		Details: details, TeamID: teamID, IP: act.IP, UserAgent: act.UserAgent}
}

// ---- reads ----

const teamCols = `t."id", t."name", COALESCE(t."description", ''), t."ownerId", COALESCE(o."name", o."email", ''),
	COALESCE(me."role"::text, ''),
	(SELECT count(*) FROM "TeamMember" x WHERE x."teamId" = t."id"),
	(SELECT count(*) FROM "TeamSharedBucket" b WHERE b."teamId" = t."id"),
	t."createdAt"
	FROM "Team" t
	LEFT JOIN "User" o ON o."id" = t."ownerId"
	LEFT JOIN "TeamMember" me ON me."teamId" = t."id" AND me."userId" = $1`

func scanTeam(r pgx.Row) (Team, error) {
	var t Team
	err := r.Scan(&t.ID, &t.Name, &t.Description, &t.Owner.ID, &t.Owner.Name, &t.MyRole, &t.Members, &t.Buckets, &t.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Team{}, ErrNotFound
	}
	return t, err
}

// team loads a team as userID sees it. Non-members get ErrNotFound, so
// team ids don't leak.
func team(ctx context.Context, q querier, userID, id string, lock bool) (Team, error) {
	sql := `SELECT ` + teamCols + ` WHERE t."id" = $2`
	if lock {
		sql += ` FOR UPDATE OF t`
	}
	t, err := scanTeam(q.QueryRow(ctx, sql, userID, id))
	if err == nil && t.MyRole == "" {
		return Team{}, ErrNotFound
	}
	return t, err
}

func (s *Service) List(ctx context.Context, userID string) ([]Team, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+teamCols+` WHERE me."userId" IS NOT NULL ORDER BY t."name", t."id"`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Team{}
	for rows.Next() {
		t, err := scanTeam(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Service) Get(ctx context.Context, userID, id string) (Detail, error) {
	t, err := team(ctx, s.pool, userID, id, false)
	if err != nil {
		return Detail{}, err
	}
	d := Detail{Team: t, MembersList: []MemberView{}, BucketsList: []BucketView{}}
	rows, err := s.pool.Query(ctx, `SELECT u."id", COALESCE(u."name", ''), u."email", m."role"::text, m."joinedAt"
		FROM "TeamMember" m JOIN "User" u ON u."id" = m."userId" WHERE m."teamId" = $1
		ORDER BY CASE m."role" WHEN 'OWNER' THEN 0 WHEN 'ADMIN' THEN 1 ELSE 2 END, lower(COALESCE(u."name", u."email"))`, id)
	if err != nil {
		return Detail{}, err
	}
	for rows.Next() {
		var m MemberView
		if err := rows.Scan(&m.ID, &m.Name, &m.Email, &m.Role, &m.JoinedAt); err != nil {
			rows.Close()
			return Detail{}, err
		}
		d.MembersList = append(d.MembersList, m)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return Detail{}, err
	}
	rows, err = s.pool.Query(ctx, `SELECT c."id", b."name", c."bucket", b."permissions"::text,
			c."userId", COALESCE(o."name", o."email", ''), b."addedById", COALESCE(a."name", a."email", ''), b."addedAt"
		FROM "TeamSharedBucket" b JOIN "S3Credential" c ON c."id" = b."s3CredentialId"
		LEFT JOIN "User" o ON o."id" = c."userId" LEFT JOIN "User" a ON a."id" = b."addedById"
		WHERE b."teamId" = $1 ORDER BY lower(b."name"), c."id"`, id)
	if err != nil {
		return Detail{}, err
	}
	for rows.Next() {
		var b BucketView
		if err := rows.Scan(&b.ID, &b.Name, &b.Bucket, &b.Permission, &b.Owner.ID, &b.Owner.Name, &b.AddedBy.ID,
			&b.AddedBy.Name, &b.AddedAt); err != nil {
			rows.Close()
			return Detail{}, err
		}
		d.BucketsList = append(d.BucketsList, b)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return Detail{}, err
	}
	if !t.MyRole.manages() {
		return d, nil
	}
	if err := s.pool.QueryRow(ctx, `SELECT "inviteCode" FROM "Team" WHERE "id" = $1`, id).Scan(&d.InviteCode); err != nil {
		return Detail{}, err
	}
	rows, err = s.pool.Query(ctx, `SELECT r."id", u."id", COALESCE(u."name", ''), u."email", r."createdAt"
		FROM "TeamJoinRequest" r JOIN "User" u ON u."id" = r."userId"
		WHERE r."teamId" = $1 AND r."status" = 'PENDING' ORDER BY r."createdAt"`, id)
	if err != nil {
		return Detail{}, err
	}
	defer rows.Close()
	d.Requests = []JoinRequest{}
	for rows.Next() {
		var r JoinRequest
		if err := rows.Scan(&r.ID, &r.User.ID, &r.User.Name, &r.User.Email, &r.CreatedAt); err != nil {
			return Detail{}, err
		}
		d.Requests = append(d.Requests, r)
	}
	return d, rows.Err()
}

// ---- team ----

func cleanName(name string) (string, error) {
	n := strings.TrimSpace(name)
	if n == "" {
		return "", &ValidationError{Msg: "Enter a team name."}
	}
	if utf8.RuneCountInString(n) > 100 {
		return "", &ValidationError{Msg: "Team names can be 100 characters at most."}
	}
	return n, nil
}

func cleanDescription(d string) (string, error) {
	d = strings.TrimSpace(d)
	if utf8.RuneCountInString(d) > 1000 {
		return "", &ValidationError{Msg: "The description can be 1000 characters at most."}
	}
	return d, nil
}

// newCode returns 12 random characters for invite links.
func newCode() string {
	const a = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789"
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = a[int(b[i])%len(a)]
	}
	return string(b)
}

type Input struct {
	Name        *string `json:"name"`
	Description *string `json:"description"`
}

func (s *Service) Create(ctx context.Context, act Actor, in Input) (Team, error) {
	if in.Name == nil {
		return Team{}, &ValidationError{Msg: "Enter a team name."}
	}
	name, err := cleanName(*in.Name)
	if err != nil {
		return Team{}, err
	}
	desc := ""
	if in.Description != nil {
		if desc, err = cleanDescription(*in.Description); err != nil {
			return Team{}, err
		}
	}
	id := ids.New()
	var out Team
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO "Team" ("id", "name", "description", "ownerId", "inviteCode", "currentMembers", "updatedAt")
			VALUES ($1, $2, NULLIF($3, ''), $4, $5, 1, `+utcNow+`)`, id, name, desc, act.UserID, newCode()); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO "TeamMember" ("id", "userId", "teamId", "role", "joinedAt")
			VALUES ($1, $2, $3, 'OWNER', `+utcNow+`)`, ids.New(), act.UserID, id); err != nil {
			return err
		}
		var err error
		out, err = team(ctx, tx, act.UserID, id, false)
		return err
	})
	if err != nil {
		return Team{}, err
	}
	s.audit.Log(ctx, s.entry(act, id, "TEAM_CREATE", name, nil))
	return out, nil
}

// managing runs fn in a transaction holding the team's row lock, after
// checking the actor's role in it.
func (s *Service) managing(ctx context.Context, act Actor, id string, need Role, fn func(tx pgx.Tx, t Team) error) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		t, err := team(ctx, tx, act.UserID, id, true)
		if err != nil {
			return err
		}
		if (need == Owner && t.MyRole != Owner) || (need == Admin && !t.MyRole.manages()) {
			return ErrForbidden
		}
		return fn(tx, t)
	})
}

func (s *Service) Update(ctx context.Context, act Actor, id string, in Input) (Team, error) {
	var out Team
	changes := map[string]any{}
	err := s.managing(ctx, act, id, Admin, func(tx pgx.Tx, t Team) error {
		name, desc := t.Name, t.Description
		var err error
		if in.Name != nil {
			if name, err = cleanName(*in.Name); err != nil {
				return err
			}
			if name != t.Name {
				changes["name"] = map[string]string{"from": t.Name, "to": name}
			}
		}
		if in.Description != nil {
			if desc, err = cleanDescription(*in.Description); err != nil {
				return err
			}
			if desc != t.Description {
				changes["description"] = true
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE "Team" SET "name" = $2, "description" = NULLIF($3, ''), "updatedAt" = `+utcNow+`
			WHERE "id" = $1`, id, name, desc); err != nil {
			return err
		}
		out, err = team(ctx, tx, act.UserID, id, false)
		return err
	})
	if err != nil {
		return Team{}, err
	}
	if len(changes) > 0 {
		s.audit.Log(ctx, s.entry(act, id, "TEAM_UPDATE", out.Name, changes))
	}
	return out, nil
}

// Delete removes the team. Its buckets stay with their owners; members
// lose access to them, and links members made from them stop working.
func (s *Service) Delete(ctx context.Context, act Actor, id string) error {
	var name string
	err := s.managing(ctx, act, id, Owner, func(tx pgx.Tx, t Team) error {
		name = t.Name
		// TeamMember does not cascade in v1's schema.
		if _, err := tx.Exec(ctx, `DELETE FROM "TeamMember" WHERE "teamId" = $1`, id); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM "Team" WHERE "id" = $1`, id)
		return err
	})
	if err != nil {
		return err
	}
	s.audit.Log(ctx, s.entry(act, id, "TEAM_DELETE", name, nil))
	return nil
}

// SetInviteCode makes a new invite code, or turns joining by code off.
func (s *Service) SetInviteCode(ctx context.Context, act Actor, id string, on bool) (*string, error) {
	var code *string
	if on {
		c := newCode()
		code = &c
	}
	var name string
	err := s.managing(ctx, act, id, Admin, func(tx pgx.Tx, t Team) error {
		name = t.Name
		_, err := tx.Exec(ctx, `UPDATE "Team" SET "inviteCode" = $2, "updatedAt" = `+utcNow+` WHERE "id" = $1`, id, code)
		return err
	})
	if err != nil {
		return nil, err
	}
	s.audit.Log(ctx, s.entry(act, id, "TEAM_UPDATE", name, map[string]any{"inviteCode": on}))
	return code, nil
}

// ---- members ----

func memberCount(ctx context.Context, tx pgx.Tx, teamID string) error {
	// v1 kept this counter on the team; keep it right in case of a rollback.
	_, err := tx.Exec(ctx, `UPDATE "Team" SET "currentMembers" = (SELECT count(*) FROM "TeamMember" WHERE "teamId" = $1)
		WHERE "id" = $1`, teamID)
	return err
}

func roleOf(ctx context.Context, q querier, teamID, userID string) (Role, error) {
	var r Role
	err := q.QueryRow(ctx, `SELECT "role"::text FROM "TeamMember" WHERE "teamId" = $1 AND "userId" = $2`, teamID, userID).Scan(&r)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	return r, err
}

func parseRole(r Role, allowOwner bool) (Role, error) {
	r = Role(strings.ToUpper(string(r)))
	switch {
	case r == "":
		return Member, nil
	case r == Member || r == Admin || (r == Owner && allowOwner):
		return r, nil
	}
	return "", &ValidationError{Msg: "The role must be MEMBER or ADMIN."}
}

type AddInput struct {
	Email string `json:"email"`
	Role  Role   `json:"role"`
}

// AddMember adds someone who already has an account here.
func (s *Service) AddMember(ctx context.Context, act Actor, id string, in AddInput) (MemberView, error) {
	role, err := parseRole(in.Role, false)
	if err != nil {
		return MemberView{}, err
	}
	email := strings.TrimSpace(in.Email)
	if email == "" {
		return MemberView{}, &ValidationError{Msg: "Enter their email address."}
	}
	var m MemberView
	var name string
	err = s.managing(ctx, act, id, Admin, func(tx pgx.Tx, t Team) error {
		name = t.Name
		err := tx.QueryRow(ctx, `SELECT "id", COALESCE("name", ''), "email" FROM "User" WHERE lower("email") = lower($1)`, email).
			Scan(&m.ID, &m.Name, &m.Email)
		if errors.Is(err, pgx.ErrNoRows) {
			return &ConflictError{Code: "no_account", Msg: "Nobody with that email has an account here yet."}
		}
		if err != nil {
			return err
		}
		if err := s.join(ctx, tx, id, m.ID, role); err != nil {
			return err
		}
		m.Role = role
		return tx.QueryRow(ctx, `SELECT "joinedAt" FROM "TeamMember" WHERE "teamId" = $1 AND "userId" = $2`, id, m.ID).Scan(&m.JoinedAt)
	})
	if err != nil {
		return MemberView{}, err
	}
	s.audit.Log(ctx, s.entry(act, id, "TEAM_MEMBER_ADD", name, map[string]any{"userId": m.ID, "email": m.Email, "role": role}))
	return m, nil
}

// join adds userID to the team and settles their pending join request.
func (s *Service) join(ctx context.Context, tx pgx.Tx, teamID, userID string, role Role) error {
	_, err := tx.Exec(ctx, `INSERT INTO "TeamMember" ("id", "userId", "teamId", "role", "joinedAt") VALUES ($1, $2, $3, $4, `+utcNow+`)`,
		ids.New(), userID, teamID, role)
	if isUnique(err) {
		return &ConflictError{Code: "already_member", Msg: "They are already in this team."}
	}
	if err != nil {
		return err
	}
	if err := settleRequests(ctx, tx, teamID, userID, "ACCEPTED"); err != nil {
		return err
	}
	return memberCount(ctx, tx, teamID)
}

// settleRequests closes userID's pending request. v1's unique index covers
// (team, user, status), so an older request with the same outcome goes.
func settleRequests(ctx context.Context, tx pgx.Tx, teamID, userID, status string) error {
	if _, err := tx.Exec(ctx, `DELETE FROM "TeamJoinRequest" WHERE "teamId" = $1 AND "userId" = $2 AND "status" = $3`,
		teamID, userID, status); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `UPDATE "TeamJoinRequest" SET "status" = $3::"TeamJoinRequestStatus", "updatedAt" = `+utcNow+`
		WHERE "teamId" = $1 AND "userId" = $2 AND "status" = 'PENDING'`, teamID, userID, status)
	return err
}

// SetRole changes a member's role. Admins can make members admins; only
// the owner can demote an admin. Making someone OWNER hands the team over:
// the old owner becomes an admin.
func (s *Service) SetRole(ctx context.Context, act Actor, id, userID string, role Role) error {
	role, err := parseRole(role, true)
	if err != nil {
		return err
	}
	var name string
	var from Role
	err = s.managing(ctx, act, id, Admin, func(tx pgx.Tx, t Team) error {
		name = t.Name
		if from, err = roleOf(ctx, tx, id, userID); err != nil {
			return err
		}
		switch {
		case from == role:
			return nil
		case role == Owner:
			if t.MyRole != Owner {
				return ErrForbidden
			}
			if _, err := tx.Exec(ctx, `UPDATE "TeamMember" SET "role" = 'ADMIN' WHERE "teamId" = $1 AND "userId" = $2`, id, act.UserID); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE "Team" SET "ownerId" = $2, "updatedAt" = `+utcNow+` WHERE "id" = $1`, id, userID); err != nil {
				return err
			}
		case from == Owner:
			return &ConflictError{Code: "owner", Msg: "Hand the team over to someone else first."}
		case from == Admin && t.MyRole != Owner && userID != act.UserID:
			return ErrForbidden
		}
		_, err := tx.Exec(ctx, `UPDATE "TeamMember" SET "role" = $3::"TeamRole" WHERE "teamId" = $1 AND "userId" = $2`, id, userID, role)
		return err
	})
	if err != nil || from == role {
		return err
	}
	s.audit.Log(ctx, s.entry(act, id, "TEAM_MEMBER_ROLE_UPDATE", name, map[string]any{"userId": userID, "from": from, "to": role}))
	return nil
}

// RemoveMember takes someone out of the team, or lets a member leave when
// userID is the actor. Their uploads stay in the team's buckets.
func (s *Service) RemoveMember(ctx context.Context, act Actor, id, userID string) error {
	leaving := userID == act.UserID
	need := Admin
	if leaving {
		need = Member
	}
	var name string
	err := s.managing(ctx, act, id, need, func(tx pgx.Tx, t Team) error {
		name = t.Name
		r, err := roleOf(ctx, tx, id, userID)
		if err != nil {
			return err
		}
		switch {
		case r == Owner && leaving:
			return &ConflictError{Code: "owner", Msg: "Hand the team over to someone else, or delete it."}
		case r == Owner:
			return ErrForbidden
		case r == Admin && !leaving && t.MyRole != Owner:
			return ErrForbidden
		}
		if _, err := tx.Exec(ctx, `DELETE FROM "TeamMember" WHERE "teamId" = $1 AND "userId" = $2`, id, userID); err != nil {
			return err
		}
		return memberCount(ctx, tx, id)
	})
	if err != nil {
		return err
	}
	if leaving {
		s.audit.Log(ctx, s.entry(act, id, "TEAM_LEAVE", name, nil))
	} else {
		s.audit.Log(ctx, s.entry(act, id, "TEAM_MEMBER_REMOVE", name, map[string]any{"userId": userID}))
	}
	return nil
}

// ---- joining by code ----

// Invite is what someone holding an invite code sees before asking to join.
type Invite struct {
	TeamID  string `json:"teamId"`
	Name    string `json:"name"`
	Owner   string `json:"owner"`
	Members int    `json:"members"`
	// Status: "member", "pending" or "" (can ask to join).
	Status string `json:"status"`
}

func (s *Service) invite(ctx context.Context, q querier, userID, code string) (Invite, error) {
	code = strings.TrimSpace(code)
	if code == "" || len(code) > 64 {
		return Invite{}, ErrNotFound
	}
	var in Invite
	err := q.QueryRow(ctx, `SELECT t."id", t."name", COALESCE(o."name", o."email", ''),
			(SELECT count(*) FROM "TeamMember" x WHERE x."teamId" = t."id"),
			CASE WHEN EXISTS (SELECT 1 FROM "TeamMember" m WHERE m."teamId" = t."id" AND m."userId" = $2) THEN 'member'
				WHEN EXISTS (SELECT 1 FROM "TeamJoinRequest" r WHERE r."teamId" = t."id" AND r."userId" = $2 AND r."status" = 'PENDING')
				THEN 'pending' ELSE '' END
		FROM "Team" t LEFT JOIN "User" o ON o."id" = t."ownerId" WHERE t."inviteCode" = $1`, code, userID).
		Scan(&in.TeamID, &in.Name, &in.Owner, &in.Members, &in.Status)
	if errors.Is(err, pgx.ErrNoRows) {
		return Invite{}, ErrNotFound
	}
	return in, err
}

func (s *Service) LookupInvite(ctx context.Context, userID, code string) (Invite, error) {
	return s.invite(ctx, s.pool, userID, code)
}

// RequestJoin asks to join the team with that invite code. An admin then
// accepts or declines, as in v1.
func (s *Service) RequestJoin(ctx context.Context, act Actor, code string) (Invite, error) {
	var in Invite
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		if in, err = s.invite(ctx, tx, act.UserID, code); err != nil {
			return err
		}
		if in.Status != "" {
			return nil
		}
		// ON CONFLICT: asked twice at once.
		_, err = tx.Exec(ctx, `INSERT INTO "TeamJoinRequest" ("id", "teamId", "userId", "status", "updatedAt")
			VALUES ($1, $2, $3, 'PENDING', `+utcNow+`) ON CONFLICT DO NOTHING`, ids.New(), in.TeamID, act.UserID)
		in.Status = "pending"
		return err
	})
	return in, err
}

// AnswerRequest accepts (adding them as a member) or declines a request.
func (s *Service) AnswerRequest(ctx context.Context, act Actor, id, requestID string, accept bool) error {
	var name, userID string
	err := s.managing(ctx, act, id, Admin, func(tx pgx.Tx, t Team) error {
		name = t.Name
		err := tx.QueryRow(ctx, `SELECT "userId" FROM "TeamJoinRequest" WHERE "id" = $1 AND "teamId" = $2 AND "status" = 'PENDING'`,
			requestID, id).Scan(&userID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if !accept {
			return settleRequests(ctx, tx, id, userID, "REJECTED")
		}
		return s.join(ctx, tx, id, userID, Member)
	})
	if err != nil {
		return err
	}
	if accept {
		s.audit.Log(ctx, s.entry(Actor{UserID: userID, IP: act.IP, UserAgent: act.UserAgent}, id, "TEAM_JOIN", name,
			map[string]any{"approvedBy": act.UserID}))
	}
	return nil
}

// ---- buckets ----

type BucketInput struct {
	Name       *string            `json:"name"` // shown to the team; defaults to the bucket name
	Permission buckets.Permission `json:"permission"`
}

// ShareBucket gives the team access to a bucket, or changes the name or
// permission it has. Only the bucket's owner can, and they must manage the
// team.
func (s *Service) ShareBucket(ctx context.Context, act Actor, id, bucketID string, in BucketInput) (BucketView, error) {
	switch in.Permission {
	case "":
		in.Permission = buckets.ReadWrite
	case buckets.ReadOnly, buckets.ReadWrite, buckets.FullAccess:
	default:
		return BucketView{}, &ValidationError{Msg: "The permission must be READ_ONLY, READ_WRITE or FULL_ACCESS."}
	}
	var teamName string
	var created bool
	var out BucketView
	err := s.managing(ctx, act, id, Admin, func(tx pgx.Tx, t Team) error {
		teamName = t.Name
		var owner, bucket string
		err := tx.QueryRow(ctx, `SELECT "userId", "bucket" FROM "S3Credential" WHERE "id" = $1`, bucketID).Scan(&owner, &bucket)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && owner != act.UserID) {
			return &ConflictError{Code: "not_your_bucket", Msg: "Only the person who connected a bucket can share it with a team."}
		}
		if err != nil {
			return err
		}
		name := bucket
		if in.Name != nil && strings.TrimSpace(*in.Name) != "" {
			if name, err = cleanName(*in.Name); err != nil {
				return err
			}
		}
		var other, otherName string
		err = tx.QueryRow(ctx, `SELECT b."teamId", t."name" FROM "TeamSharedBucket" b JOIN "Team" t ON t."id" = b."teamId"
			WHERE b."s3CredentialId" = $1 FOR UPDATE OF b`, bucketID).Scan(&other, &otherName)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			created = true
			if _, err := tx.Exec(ctx, `INSERT INTO "TeamSharedBucket" ("id", "teamId", "s3CredentialId", "name", "addedAt", "addedById", "permissions")
				VALUES ($1, $2, $3, $4, `+utcNow+`, $5, $6)`, ids.New(), id, bucketID, name, act.UserID, in.Permission); err != nil {
				return err
			}
		case err != nil:
			return err
		case other != id:
			return &ConflictError{Code: "shared_elsewhere", Msg: "This bucket is already shared with the team \"" + otherName + "\". Remove it there first."}
		default:
			if _, err := tx.Exec(ctx, `UPDATE "TeamSharedBucket" SET "name" = $2, "permissions" = $3 WHERE "s3CredentialId" = $1`,
				bucketID, name, in.Permission); err != nil {
				return err
			}
		}
		out = BucketView{ID: bucketID, Name: name, Bucket: bucket, Permission: in.Permission, Owner: Person{ID: owner}}
		return nil
	})
	if err != nil {
		return BucketView{}, err
	}
	s.audit.Log(ctx, s.entry(act, id, "TEAM_BUCKET_ADD", teamName, map[string]any{
		"bucketId": bucketID, "name": out.Name, "permission": in.Permission, "updated": !created}))
	return out, nil
}

// UnshareBucket takes a bucket away from the team. The bucket's owner or a
// team admin can.
func (s *Service) UnshareBucket(ctx context.Context, act Actor, id, bucketID string) error {
	var teamName string
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		t, err := team(ctx, tx, act.UserID, id, true)
		if err != nil {
			return err
		}
		teamName = t.Name
		var owner string
		err = tx.QueryRow(ctx, `SELECT c."userId" FROM "TeamSharedBucket" b JOIN "S3Credential" c ON c."id" = b."s3CredentialId"
			WHERE b."teamId" = $1 AND b."s3CredentialId" = $2`, id, bucketID).Scan(&owner)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if owner != act.UserID && !t.MyRole.manages() {
			return ErrForbidden
		}
		_, err = tx.Exec(ctx, `DELETE FROM "TeamSharedBucket" WHERE "teamId" = $1 AND "s3CredentialId" = $2`, id, bucketID)
		return err
	})
	if err != nil {
		return err
	}
	s.audit.Log(ctx, s.entry(act, id, "TEAM_BUCKET_REMOVE", teamName, map[string]any{"bucketId": bucketID}))
	return nil
}
