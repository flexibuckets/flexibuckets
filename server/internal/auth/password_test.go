package auth_test

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/flexibuckets/flexibuckets/server/internal/auth"
	"github.com/flexibuckets/flexibuckets/server/internal/server"
)

type sentReset struct{ to, name, link string }

type fakeMailer struct {
	mu   sync.Mutex
	on   bool
	sent []sentReset
	got  chan struct{}
}

func (m *fakeMailer) Configured(context.Context) bool { return m.on }
func (m *fakeMailer) SendPasswordReset(_ context.Context, to, name, link string, _ time.Duration) error {
	m.mu.Lock()
	m.sent = append(m.sent, sentReset{to, name, link})
	m.mu.Unlock()
	m.got <- struct{}{}
	return nil
}

func (m *fakeMailer) wait(t *testing.T) sentReset {
	t.Helper()
	select {
	case <-m.got:
	case <-time.After(5 * time.Second):
		t.Fatal("no reset email")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sent[len(m.sent)-1]
}

func newResetEnv(t *testing.T, mailer *fakeMailer) *env {
	t.Helper()
	store, clk := newFakeStore(), newClock()
	store.signupsAllowed = true
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	svc := auth.NewService(store, auth.Options{Now: clk.Now, Logger: log, SessionTTL: 24 * time.Hour, LoginAttempts: 5,
		Mailer: mailer, PublicURL: "https://files.test/"})
	h := server.New(server.Deps{Auth: auth.NewHandler(svc, auth.HTTPOptions{Logger: log}), Logger: log, Version: "test"})
	return &env{t: t, store: store, clock: clk, h: h}
}

func TestPasswordResetFlow(t *testing.T) {
	m := &fakeMailer{on: true, got: make(chan struct{}, 4)}
	e := newResetEnv(t, m)
	reg := e.do(req{method: "POST", path: "/api/v2/auth/register", body: `{"email":"ann@example.com","password":"old password","name":"Ann"}`})
	wantStatus(t, reg, 201)
	other := sessionCookie(t, e.do(req{method: "POST", path: "/api/v2/auth/login", body: `{"email":"ann@example.com","password":"old password"}`}))

	if !strings.Contains(e.do(req{method: "GET", path: "/api/v2/auth/setup"}).Body.String(), `"passwordReset":true`) {
		t.Fatal("setup doesn't say reset works")
	}
	// Known and unknown addresses get the same answer; only one email.
	for _, addr := range []string{"Ann@Example.com", "nobody@example.com"} {
		rec := e.do(req{method: "POST", path: "/api/v2/auth/password/forgot", body: `{"email":"` + addr + `"}`})
		wantStatus(t, rec, 202)
	}
	sent := m.wait(t)
	time.Sleep(50 * time.Millisecond)
	if len(m.sent) != 1 || sent.to != "ann@example.com" || sent.name != "Ann" ||
		!strings.HasPrefix(sent.link, "https://files.test/reset-password#token=") {
		t.Fatalf("sent = %+v", m.sent)
	}
	token := strings.TrimPrefix(sent.link, "https://files.test/reset-password#token=")

	wantStatus(t, e.do(req{method: "POST", path: "/api/v2/auth/password/reset", body: `{"token":"` + token + `","password":"short"}`}), 400)
	wantStatus(t, e.do(req{method: "POST", path: "/api/v2/auth/password/reset", body: `{"token":"nope","password":"new password!"}`}), 400)
	wantStatus(t, e.do(req{method: "POST", path: "/api/v2/auth/password/reset", body: `{"token":"` + token + `","password":"new password!"}`}), 204)
	// Used once; every session is gone; the new password works.
	if rec := e.do(req{method: "POST", path: "/api/v2/auth/password/reset", body: `{"token":"` + token + `","password":"another one!"}`}); rec.Code != 400 ||
		!strings.Contains(rec.Body.String(), "invalid_token") {
		t.Fatalf("reuse = %d %s", rec.Code, rec.Body)
	}
	if e.store.sessionCount() != 0 {
		t.Fatalf("%d sessions left", e.store.sessionCount())
	}
	wantStatus(t, e.do(req{method: "GET", path: "/api/v2/auth/me", cookie: other}), 401)
	wantStatus(t, e.do(req{method: "POST", path: "/api/v2/auth/login", body: `{"email":"ann@example.com","password":"old password"}`}), 401)
	wantStatus(t, e.do(req{method: "POST", path: "/api/v2/auth/login", body: `{"email":"ann@example.com","password":"new password!"}`}), 200)

	// Links expire after an hour.
	wantStatus(t, e.do(req{method: "POST", path: "/api/v2/auth/password/forgot", body: `{"email":"ann@example.com"}`}), 202)
	late := strings.TrimPrefix(m.wait(t).link, "https://files.test/reset-password#token=")
	e.clock.Add(61 * time.Minute)
	wantStatus(t, e.do(req{method: "POST", path: "/api/v2/auth/password/reset", body: `{"token":"` + late + `","password":"too late!!"}`}), 400)

	// Asking too often is refused.
	codes := map[int]int{}
	for range 6 {
		codes[e.do(req{method: "POST", path: "/api/v2/auth/password/forgot", body: `{"email":"ann@example.com"}`}).Code]++
	}
	if codes[429] == 0 {
		t.Fatalf("no rate limit: %v", codes)
	}
	var actions []string
	for _, a := range e.store.audits {
		actions = append(actions, a.action)
	}
	if !strings.Contains(strings.Join(actions, ","), "USER_PASSWORD_RESET") {
		t.Fatalf("audit = %v", actions)
	}
}

func TestForgotWithoutEmail(t *testing.T) {
	m := &fakeMailer{on: false, got: make(chan struct{}, 1)}
	e := newResetEnv(t, m)
	wantStatus(t, e.do(req{method: "POST", path: "/api/v2/auth/register", body: `{"email":"ann@example.com","password":"old password"}`}), 201)
	if !strings.Contains(e.do(req{method: "GET", path: "/api/v2/auth/setup"}).Body.String(), `"passwordReset":false`) {
		t.Fatal("setup claims reset works")
	}
	wantStatus(t, e.do(req{method: "POST", path: "/api/v2/auth/password/forgot", body: `{"email":"ann@example.com"}`}), 202)
	time.Sleep(50 * time.Millisecond)
	if len(m.sent) != 0 {
		t.Fatal("sent without email set up")
	}
	wantStatus(t, e.do(req{method: "POST", path: "/api/v2/auth/password/forgot", body: `{"email":"not an email"}`}), 400)
}

func TestChangePassword(t *testing.T) {
	e := newResetEnv(t, &fakeMailer{got: make(chan struct{}, 1)})
	me := sessionCookie(t, e.do(req{method: "POST", path: "/api/v2/auth/register", body: `{"email":"ann@example.com","password":"old password"}`}))
	other := sessionCookie(t, e.do(req{method: "POST", path: "/api/v2/auth/login", body: `{"email":"ann@example.com","password":"old password"}`}))

	wantStatus(t, e.do(req{method: "PUT", path: "/api/v2/auth/password", cookie: me, body: `{"currentPassword":"wrong","newPassword":"new password!"}`}), 400)
	wantStatus(t, e.do(req{method: "PUT", path: "/api/v2/auth/password", body: `{"currentPassword":"old password","newPassword":"new password!"}`}), 401)
	wantStatus(t, e.do(req{method: "PUT", path: "/api/v2/auth/password", cookie: me, body: `{"currentPassword":"old password","newPassword":"new password!"}`}), 204)
	// This session stays; the other one is signed out.
	wantStatus(t, e.do(req{method: "GET", path: "/api/v2/auth/me", cookie: me}), 200)
	wantStatus(t, e.do(req{method: "GET", path: "/api/v2/auth/me", cookie: other}), 401)
	wantStatus(t, e.do(req{method: "POST", path: "/api/v2/auth/login", body: `{"email":"ann@example.com","password":"new password!"}`}), 200)
	// Cross-site is refused.
	wantStatus(t, e.do(req{method: "PUT", path: "/api/v2/auth/password", cookie: me, headers: map[string]string{"Origin": "https://evil.test"},
		body: `{"currentPassword":"new password!","newPassword":"hijacked!!"}`}), 403)
	_ = http.StatusOK
}
