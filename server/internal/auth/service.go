// Package auth replaces v1's Auth.js setup: email/password login, server-side
// sessions in an HttpOnly cookie, and Bearer API keys for the existing
// ApiKey table.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/mail"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/flexibuckets/flexibuckets/server/internal/crypto"
	"github.com/flexibuckets/flexibuckets/server/internal/ids"
	"github.com/flexibuckets/flexibuckets/server/internal/ratelimit"
)

const (
	MinPasswordLen = 8
	// bcrypt only uses the first 72 bytes; refuse longer so nobody is surprised.
	MaxPasswordBytes = 72
	// A session's expiry and last-seen time are refreshed at most this often.
	touchInterval = time.Hour
)

// dummyHash is compared against when the email is unknown, so a failed login
// takes the same time whether or not the account exists.
var dummyHash, _ = crypto.HashPassword("flexibuckets-timing-equaliser")

type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

type Service struct {
	store   Store
	log     *slog.Logger
	ttl     time.Duration
	now     func() time.Time
	limiter *ratelimit.Limiter

	mailer    ResetMailer
	publicURL string
	publicFn  func() string
	resetTTL  time.Duration
}

type Options struct {
	SessionTTL time.Duration
	Logger     *slog.Logger
	Now        func() time.Time // for tests
	// Login attempts allowed per IP and per email within LoginWindow.
	LoginAttempts int
	LoginWindow   time.Duration
	// Mailer and PublicURL make "forgot password" work. ResetTTL is how
	// long a reset link works (default 1h).
	Mailer    ResetMailer
	PublicURL string
	// PublicURLFn, if set, is used instead of PublicURL.
	PublicURLFn func() string
	ResetTTL    time.Duration
}

func NewService(store Store, o Options) *Service {
	if o.SessionTTL == 0 {
		o.SessionTTL = 30 * 24 * time.Hour
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.LoginAttempts == 0 {
		o.LoginAttempts = 10
	}
	if o.LoginWindow == 0 {
		o.LoginWindow = 15 * time.Minute
	}
	if o.ResetTTL == 0 {
		o.ResetTTL = time.Hour
	}
	return &Service{
		store:   store,
		log:     o.Logger,
		ttl:     o.SessionTTL,
		now:     o.Now,
		limiter: ratelimit.New(o.LoginAttempts, o.LoginWindow, o.Now),

		mailer:    o.Mailer,
		publicURL: strings.TrimRight(o.PublicURL, "/"),
		publicFn:  o.PublicURLFn,
		resetTTL:  o.ResetTTL,
	}
}

// NewToken returns a random session token and its storage id (sha256 hex).
func NewToken() (token, id string) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	token = base64.RawURLEncoding.EncodeToString(b)
	return token, tokenID(token)
}

func tokenID(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func normaliseEmail(s string) (string, error) {
	s = strings.TrimSpace(s)
	addr, err := mail.ParseAddress(s)
	if err != nil || addr.Address != s || len(s) > 254 {
		return "", &ValidationError{"Enter a valid email address"}
	}
	return strings.ToLower(s), nil
}

func checkNewPassword(pw string) error {
	if utf8.RuneCountInString(pw) < MinPasswordLen {
		return &ValidationError{fmt.Sprintf("Password must be at least %d characters", MinPasswordLen)}
	}
	if len(pw) > MaxPasswordBytes {
		return &ValidationError{fmt.Sprintf("Password must be at most %d bytes", MaxPasswordBytes)}
	}
	return nil
}

// SetupState tells the UI whether this is a fresh install and whether
// signups are open.
func (s *Service) SetupState(ctx context.Context) (needsSetup, signupsAllowed bool, err error) {
	n, allowed, err := s.store.SetupState(ctx)
	return n == 0, n == 0 || allowed, err
}

// Register creates a user. The first user becomes admin; after that, signups
// need Settings.allowSignups, as in v1.
func (s *Service) Register(ctx context.Context, email, password, name string, meta ClientMeta) (User, error) {
	email, err := normaliseEmail(email)
	if err != nil {
		return User{}, err
	}
	if err := checkNewPassword(password); err != nil {
		return User{}, err
	}
	name = strings.TrimSpace(name)
	if utf8.RuneCountInString(name) > 100 {
		return User{}, &ValidationError{"Name must be at most 100 characters"}
	}
	hash, err := crypto.HashPassword(password)
	if err != nil {
		return User{}, err
	}
	u, err := s.store.CreateUser(ctx, NewUser{ID: ids.New(), Email: email, Name: name, PasswordHash: hash},
		func(count int, allowed bool) (bool, error) {
			if count == 0 {
				return true, nil
			}
			if !allowed {
				return false, ErrSignupsOff
			}
			return false, nil
		})
	if err != nil {
		return User{}, err
	}
	s.audit(ctx, u.ID, "USER_SIGNUP", meta)
	return u, nil
}

// Login checks the password and starts a session. It returns the cookie token.
func (s *Service) Login(ctx context.Context, email, password string, meta ClientMeta) (User, string, error) {
	emailKey := "email:" + strings.ToLower(strings.TrimSpace(email))
	ipKey := "ip:" + meta.IP
	if !s.limiter.Allow(ipKey) || !s.limiter.Allow(emailKey) {
		return User{}, "", ErrRateLimited
	}
	u, err := s.store.UserByEmail(ctx, strings.TrimSpace(email))
	if errors.Is(err, ErrNotFound) || (err == nil && u.PasswordHash == "") {
		crypto.CheckPassword(dummyHash, password)
		s.limiter.Fail(ipKey)
		s.limiter.Fail(emailKey)
		return User{}, "", ErrBadLogin
	}
	if err != nil {
		return User{}, "", err
	}
	if !crypto.CheckPassword(u.PasswordHash, password) {
		s.limiter.Fail(ipKey)
		s.limiter.Fail(emailKey)
		return User{}, "", ErrBadLogin
	}
	s.limiter.Reset(emailKey)

	token, id := NewToken()
	now := s.now().UTC()
	if err := s.store.CreateSession(ctx, Session{
		ID: id, UserID: u.ID, ExpiresAt: now.Add(s.ttl), LastSeenAt: now,
		UserAgent: truncate(meta.UserAgent, 512), IP: meta.IP,
	}); err != nil {
		return User{}, "", err
	}
	s.audit(ctx, u.ID, "USER_SIGNIN", meta)
	return u, token, nil
}

// Logout ends the session for token. Unknown tokens are not an error.
func (s *Service) Logout(ctx context.Context, token string) error {
	if token == "" {
		return nil
	}
	return s.store.DeleteSession(ctx, tokenID(token))
}

// UserForSession resolves a session cookie value, sliding its expiry.
func (s *Service) UserForSession(ctx context.Context, token string) (User, error) {
	if token == "" || len(token) > 128 {
		return User{}, ErrNotFound
	}
	now := s.now().UTC()
	ss, err := s.store.SessionByID(ctx, tokenID(token), now)
	if err != nil {
		return User{}, err
	}
	u, err := s.store.UserByID(ctx, ss.UserID)
	if err != nil {
		return User{}, err
	}
	if now.Sub(ss.LastSeenAt) >= touchInterval {
		if err := s.store.TouchSession(ctx, ss.ID, now, now.Add(s.ttl)); err != nil {
			s.log.Warn("session touch failed", "err", err)
		}
	}
	return u, nil
}

// UserForAPIKey resolves a Bearer API key made by v1 or v2.
func (s *Service) UserForAPIKey(ctx context.Context, key string) (User, APIKey, error) {
	if key == "" || len(key) > 256 {
		return User{}, APIKey{}, ErrNotFound
	}
	return s.store.UserByAPIKeyHash(ctx, crypto.HashAPIKey(key))
}

// CleanupLoop deletes expired sessions until ctx is done.
func (s *Service) CleanupLoop(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		if n, err := s.store.DeleteExpiredSessions(ctx, s.now().UTC()); err != nil {
			if ctx.Err() == nil {
				s.log.Warn("expired session cleanup failed", "err", err)
			}
		} else if n > 0 {
			s.log.Info("deleted expired sessions", "count", n)
		}
		s.limiter.Sweep()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (s *Service) audit(ctx context.Context, userID, action string, meta ClientMeta) {
	meta.UserAgent = truncate(meta.UserAgent, 512)
	if err := s.store.Audit(ctx, userID, action, meta); err != nil {
		s.log.Error("audit log write failed", "action", action, "err", err)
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
