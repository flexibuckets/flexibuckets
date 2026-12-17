package teams_test

// Team tests against real Postgres. They run only when FB_TEST_DATABASE_URL
// is set, and they wipe the public schema.

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/flexibuckets/flexibuckets/server/internal/audit"
	"github.com/flexibuckets/flexibuckets/server/internal/buckets"
	"github.com/flexibuckets/flexibuckets/server/internal/crypto"
	"github.com/flexibuckets/flexibuckets/server/internal/db"
	"github.com/flexibuckets/flexibuckets/server/internal/s3x"
	"github.com/flexibuckets/flexibuckets/server/internal/teams"
)

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

type okBuckets struct{}

func (okBuckets) Verify(context.Context, s3x.Conn) (bool, error)     { return false, nil }
func (okBuckets) Usage(context.Context, s3x.Conn) (s3x.Usage, error) { return s3x.Usage{}, nil }
func (okBuckets) SetCORS(context.Context, s3x.Conn, []string) error  { return nil }

var (
	alice = teams.Actor{UserID: "alice"}
	bob   = teams.Actor{UserID: "bob"}
	carol = teams.Actor{UserID: "carol"}
	dave  = teams.Actor{UserID: "dave"}
)

type env struct {
	t      *testing.T
	ctx    context.Context
	pool   *pgxpool.Pool
	svc    *teams.Service
	bkt    *buckets.Service
	aliceB string // alice's bucket
	bobB   string // bob's bucket
}

func setup(t *testing.T) *env {
	t.Helper()
	url := os.Getenv("FB_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("FB_TEST_DATABASE_URL not set; skipping Postgres test")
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
	if err := db.Migrate(ctx, pool, quiet); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO "User" ("id", "email", "name", "updatedAt") VALUES
		('alice', 'alice@example.com', 'Alice', now()), ('bob', 'Bob@Example.com', 'Bob', now()),
		('carol', 'carol@example.com', 'Carol', now()), ('dave', 'dave@example.com', NULL, now())`); err != nil {
		t.Fatal(err)
	}
	cipher, _ := crypto.NewCipher(base64.StdEncoding.EncodeToString(make([]byte, 32)))
	bkt := buckets.NewService(buckets.NewPGStore(pool), cipher, buckets.Options{S3: okBuckets{}, Logger: quiet})
	mk := func(user, name string) string {
		v, _, err := bkt.Create(ctx, buckets.Actor{UserID: user}, buckets.Input{Bucket: name, Endpoint: "http://localhost:9",
			Region: "us-east-1", AccessKey: "AKIA" + strings.ToUpper(user) + "000000", SecretKey: "secret-" + user})
		if err != nil {
			t.Fatal(err)
		}
		return v.ID
	}
	return &env{t: t, ctx: ctx, pool: pool, bkt: bkt, svc: teams.NewService(pool, teams.Options{Audit: audit.NewPG(pool, quiet), Logger: quiet}),
		aliceB: mk("alice", "alice-photos"), bobB: mk("bob", "bob-docs")}
}

func (e *env) bucketsOf(user string) []string {
	e.t.Helper()
	vs, err := e.bkt.List(e.ctx, user)
	if err != nil {
		e.t.Fatal(err)
	}
	var out []string
	for _, v := range vs {
		out = append(out, v.Name+":"+string(v.Access.Permission))
	}
	return out
}

func is(err error, target error) bool { return errors.Is(err, target) }

func code(err error) string {
	var ce *teams.ConflictError
	if errors.As(err, &ce) {
		return ce.Code
	}
	return ""
}

func TestTeamLifecycle(t *testing.T) {
	e := setup(t)
	name := "Studio"
	team, err := e.svc.Create(e.ctx, alice, teams.Input{Name: &name})
	if err != nil || team.MyRole != teams.Owner || team.Members != 1 || team.Owner.Name != "Alice" {
		t.Fatalf("create = %+v, %v", team, err)
	}
	blank := "  "
	if _, err := e.svc.Create(e.ctx, alice, teams.Input{Name: &blank}); err == nil {
		t.Fatal("blank name accepted")
	}

	// Add by email (any case); unknown emails and duplicates are refused.
	if m, err := e.svc.AddMember(e.ctx, alice, team.ID, teams.AddInput{Email: "bob@example.COM"}); err != nil || m.Role != teams.Member || m.ID != "bob" {
		t.Fatalf("add bob = %+v, %v", m, err)
	}
	if _, err := e.svc.AddMember(e.ctx, alice, team.ID, teams.AddInput{Email: "bob@example.com"}); code(err) != "already_member" {
		t.Fatalf("add twice: %v", err)
	}
	if _, err := e.svc.AddMember(e.ctx, alice, team.ID, teams.AddInput{Email: "nobody@example.com"}); code(err) != "no_account" {
		t.Fatalf("unknown email: %v", err)
	}
	// Members can't manage; strangers can't even see the team.
	if _, err := e.svc.AddMember(e.ctx, bob, team.ID, teams.AddInput{Email: "carol@example.com"}); !is(err, teams.ErrForbidden) {
		t.Fatalf("member adding: %v", err)
	}
	if _, err := e.svc.Get(e.ctx, "carol", team.ID); !is(err, teams.ErrNotFound) {
		t.Fatalf("stranger get: %v", err)
	}
	if d, _ := e.svc.Get(e.ctx, "bob", team.ID); d.InviteCode != nil || d.Requests != nil || len(d.MembersList) != 2 {
		t.Fatalf("member's view = %+v", d)
	}

	// Roles: admins promote members but can't demote other admins.
	if err := e.svc.SetRole(e.ctx, alice, team.ID, "bob", teams.Admin); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.AddMember(e.ctx, bob, team.ID, teams.AddInput{Email: "carol@example.com", Role: teams.Admin}); err != nil {
		t.Fatalf("admin adding admin: %v", err)
	}
	if err := e.svc.SetRole(e.ctx, bob, team.ID, "carol", teams.Member); !is(err, teams.ErrForbidden) {
		t.Fatalf("admin demoting admin: %v", err)
	}
	if err := e.svc.RemoveMember(e.ctx, bob, team.ID, "carol"); !is(err, teams.ErrForbidden) {
		t.Fatalf("admin removing admin: %v", err)
	}
	if err := e.svc.SetRole(e.ctx, bob, team.ID, "alice", teams.Member); code(err) != "owner" {
		t.Fatalf("demoting the owner: %v", err)
	}
	if err := e.svc.SetRole(e.ctx, bob, team.ID, "bob", teams.Owner); !is(err, teams.ErrForbidden) {
		t.Fatalf("admin taking ownership: %v", err)
	}
	if err := e.svc.RemoveMember(e.ctx, alice, team.ID, "alice"); code(err) != "owner" {
		t.Fatalf("owner leaving: %v", err)
	}

	// Handing over: Bob owns it, Alice becomes an admin.
	if err := e.svc.SetRole(e.ctx, alice, team.ID, "bob", teams.Owner); err != nil {
		t.Fatal(err)
	}
	d, _ := e.svc.Get(e.ctx, "alice", team.ID)
	if d.Owner.ID != "bob" || d.MyRole != teams.Admin || d.MembersList[0].ID != "bob" {
		t.Fatalf("after hand-over = %+v", d)
	}
	if err := e.svc.Delete(e.ctx, alice, team.ID); !is(err, teams.ErrForbidden) {
		t.Fatalf("admin deleting: %v", err)
	}

	// Carol leaves; Bob removes Alice; then deletes the team.
	if err := e.svc.RemoveMember(e.ctx, carol, team.ID, "carol"); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.RemoveMember(e.ctx, bob, team.ID, "alice"); err != nil {
		t.Fatal(err)
	}
	var count int
	_ = e.pool.QueryRow(e.ctx, `SELECT "currentMembers" FROM "Team" WHERE "id" = $1`, team.ID).Scan(&count)
	if count != 1 {
		t.Fatalf("currentMembers = %d", count)
	}
	if err := e.svc.Delete(e.ctx, bob, team.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if l, _ := e.svc.List(e.ctx, "bob"); len(l) != 0 {
		t.Fatalf("teams after delete = %+v", l)
	}

	var acts []string
	rows, _ := e.pool.Query(e.ctx, `SELECT DISTINCT "action"::text FROM "AuditLog" WHERE "teamId" = $1 ORDER BY 1`, team.ID)
	for rows.Next() {
		var a string
		_ = rows.Scan(&a)
		acts = append(acts, a)
	}
	rows.Close()
	want := "TEAM_CREATE,TEAM_DELETE,TEAM_LEAVE,TEAM_MEMBER_ADD,TEAM_MEMBER_REMOVE,TEAM_MEMBER_ROLE_UPDATE"
	if strings.Join(acts, ",") != want {
		t.Fatalf("audit = %v", acts)
	}
}

func TestJoinByInviteCode(t *testing.T) {
	e := setup(t)
	name := "Family"
	team, _ := e.svc.Create(e.ctx, alice, teams.Input{Name: &name})
	d, _ := e.svc.Get(e.ctx, "alice", team.ID)
	if d.InviteCode == nil || len(*d.InviteCode) != 12 {
		t.Fatalf("invite code = %v", d.InviteCode)
	}
	code1 := *d.InviteCode

	in, err := e.svc.LookupInvite(e.ctx, "dave", code1)
	if err != nil || in.Name != "Family" || in.Owner != "Alice" || in.Status != "" {
		t.Fatalf("lookup = %+v, %v", in, err)
	}
	if in, err = e.svc.RequestJoin(e.ctx, dave, code1); err != nil || in.Status != "pending" {
		t.Fatalf("join = %+v, %v", in, err)
	}
	if in, err = e.svc.RequestJoin(e.ctx, dave, code1); err != nil || in.Status != "pending" {
		t.Fatalf("join again = %+v, %v", in, err)
	}
	if _, err := e.svc.RequestJoin(e.ctx, carol, code1); err != nil {
		t.Fatal(err)
	}
	if in, _ := e.svc.LookupInvite(e.ctx, "alice", code1); in.Status != "member" {
		t.Fatalf("owner's status = %q", in.Status)
	}
	// Not a member until an admin says yes.
	if _, err := e.svc.Get(e.ctx, "dave", team.ID); !is(err, teams.ErrNotFound) {
		t.Fatalf("pending member can see team: %v", err)
	}
	d, _ = e.svc.Get(e.ctx, "alice", team.ID)
	if len(d.Requests) != 2 {
		t.Fatalf("requests = %+v", d.Requests)
	}
	var daveReq, carolReq string
	for _, r := range d.Requests {
		if r.User.ID == "dave" {
			daveReq = r.ID
		} else {
			carolReq = r.ID
		}
	}
	if err := e.svc.AnswerRequest(e.ctx, alice, team.ID, daveReq, true); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.AnswerRequest(e.ctx, alice, team.ID, carolReq, false); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.AnswerRequest(e.ctx, alice, team.ID, carolReq, true); !is(err, teams.ErrNotFound) {
		t.Fatalf("answering twice: %v", err)
	}
	if d, err := e.svc.Get(e.ctx, "dave", team.ID); err != nil || d.MyRole != teams.Member {
		t.Fatalf("dave after accept = %+v, %v", d, err)
	}
	// Declined people can ask again.
	if in, _ := e.svc.RequestJoin(e.ctx, carol, code1); in.Status != "pending" {
		t.Fatalf("carol again = %+v", in)
	}

	// A new code retires the old one; turning it off stops joining.
	code2, err := e.svc.SetInviteCode(e.ctx, alice, team.ID, true)
	if err != nil || code2 == nil || *code2 == code1 {
		t.Fatalf("new code = %v, %v", code2, err)
	}
	if _, err := e.svc.LookupInvite(e.ctx, "bob", code1); !is(err, teams.ErrNotFound) {
		t.Fatalf("old code: %v", err)
	}
	if _, err := e.svc.SetInviteCode(e.ctx, dave, team.ID, false); !is(err, teams.ErrForbidden) {
		t.Fatalf("member changing code: %v", err)
	}
	if _, err := e.svc.SetInviteCode(e.ctx, alice, team.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.RequestJoin(e.ctx, bob, *code2); !is(err, teams.ErrNotFound) {
		t.Fatalf("disabled code: %v", err)
	}
}

func TestTeamBuckets(t *testing.T) {
	e := setup(t)
	n1, n2 := "Studio", "Other"
	team, _ := e.svc.Create(e.ctx, alice, teams.Input{Name: &n1})
	other, _ := e.svc.Create(e.ctx, bob, teams.Input{Name: &n2})
	if _, err := e.svc.AddMember(e.ctx, alice, team.ID, teams.AddInput{Email: "bob@example.com", Role: teams.Admin}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.AddMember(e.ctx, alice, team.ID, teams.AddInput{Email: "carol@example.com"}); err != nil {
		t.Fatal(err)
	}

	// Only the bucket's owner can share it (v1 let any admin attach any bucket).
	if _, err := e.svc.ShareBucket(e.ctx, bob, team.ID, e.aliceB, teams.BucketInput{}); code(err) != "not_your_bucket" {
		t.Fatalf("sharing someone else's bucket: %v", err)
	}
	if _, err := e.svc.ShareBucket(e.ctx, alice, team.ID, e.aliceB, teams.BucketInput{Permission: "WRITE"}); err == nil {
		t.Fatal("bad permission accepted")
	}
	shown := "Shared photos"
	b, err := e.svc.ShareBucket(e.ctx, alice, team.ID, e.aliceB, teams.BucketInput{Name: &shown, Permission: buckets.ReadOnly})
	if err != nil || b.Name != "Shared photos" || b.Bucket != "alice-photos" {
		t.Fatalf("share = %+v, %v", b, err)
	}
	// The team sees it under the shared name; the owner keeps the real one.
	if got := strings.Join(e.bucketsOf("carol"), ","); got != "Shared photos:READ_ONLY" {
		t.Fatalf("carol's buckets = %s", got)
	}
	if got := strings.Join(e.bucketsOf("alice"), ","); got != "alice-photos:FULL_ACCESS" {
		t.Fatalf("alice's buckets = %s", got)
	}
	// Changing the permission; a bucket can be in one team only.
	if _, err := e.svc.ShareBucket(e.ctx, alice, team.ID, e.aliceB, teams.BucketInput{Permission: buckets.ReadWrite}); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(e.bucketsOf("carol"), ","); got != "alice-photos:READ_WRITE" {
		t.Fatalf("after update = %s", got)
	}
	if _, err := e.svc.ShareBucket(e.ctx, bob, other.ID, e.bobB, teams.BucketInput{}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.ShareBucket(e.ctx, bob, team.ID, e.bobB, teams.BucketInput{}); code(err) != "shared_elsewhere" {
		t.Fatalf("second team: %v", err)
	}
	// Members can't share their buckets into the team without managing it.
	if _, err := e.svc.ShareBucket(e.ctx, carol, team.ID, e.aliceB, teams.BucketInput{}); !is(err, teams.ErrForbidden) {
		t.Fatalf("member sharing: %v", err)
	}
	d, _ := e.svc.Get(e.ctx, "carol", team.ID)
	if len(d.BucketsList) != 1 || d.BucketsList[0].Owner.Name != "Alice" || d.BucketsList[0].AddedBy.ID != "alice" {
		t.Fatalf("team buckets = %+v", d.BucketsList)
	}

	// Leaving the team takes the bucket away.
	if err := e.svc.RemoveMember(e.ctx, carol, team.ID, "carol"); err != nil {
		t.Fatal(err)
	}
	if got := e.bucketsOf("carol"); len(got) != 0 {
		t.Fatalf("carol after leaving = %v", got)
	}
	// Members can't unshare; admins and the owner can.
	if err := e.svc.UnshareBucket(e.ctx, carol, team.ID, e.aliceB); !is(err, teams.ErrNotFound) {
		t.Fatalf("ex-member unsharing: %v", err)
	}
	if err := e.svc.UnshareBucket(e.ctx, bob, team.ID, e.aliceB); err != nil {
		t.Fatalf("admin unsharing: %v", err)
	}
	if got := strings.Join(e.bucketsOf("bob"), ","); got != "bob-docs:FULL_ACCESS" {
		t.Fatalf("bob's buckets = %s", got)
	}
	if err := e.svc.UnshareBucket(e.ctx, alice, team.ID, e.aliceB); !is(err, teams.ErrNotFound) {
		t.Fatalf("unsharing twice: %v", err)
	}

	// Deleting a team leaves its buckets with their owners.
	if err := e.svc.Delete(e.ctx, bob, other.ID); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(e.bucketsOf("bob"), ","); got != "bob-docs:FULL_ACCESS" {
		t.Fatalf("bob after team delete = %s", got)
	}
}
