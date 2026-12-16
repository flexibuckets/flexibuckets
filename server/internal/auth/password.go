package auth

import (
	"context"
	"crypto/rand"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/flexibuckets/flexibuckets/server/internal/crypto"
)

// ResetMailer sends password reset emails. The email package implements
// it; auth doesn't import email, which imports auth.
type ResetMailer interface {
	Configured(ctx context.Context) bool
	SendPasswordReset(ctx context.Context, to, name, link string, ttl time.Duration) error
}

// ErrBadResetToken: the reset link is unknown, used or expired.
var ErrBadResetToken = errors.New("auth: reset link is invalid or expired")

// UpdateProfile changes the user's display name.
func (s *Service) UpdateProfile(ctx context.Context, userID, name string, meta ClientMeta) (User, error) {
	name = strings.TrimSpace(name)
	if utf8.RuneCountInString(name) > 100 {
		return User{}, &ValidationError{"Name must be at most 100 characters"}
	}
	u, err := s.store.SetName(ctx, userID, name)
	if err != nil {
		return User{}, err
	}
	s.audit(ctx, userID, "USER_SETTINGS_UPDATE", meta)
	return u, nil
}

// ResetAvailable reports whether "forgot password" can send email.
func (s *Service) ResetAvailable(ctx context.Context) bool {
	return s.mailer != nil && s.siteURL() != "" && s.mailer.Configured(ctx)
}

// ForgotPassword emails a reset link if the address has an account. It
// answers the same way whether or not it does: the email goes out in the
// background, so neither the answer nor its timing tells.
func (s *Service) ForgotPassword(ctx context.Context, email string, meta ClientMeta) error {
	ipKey := "forgot-ip:" + meta.IP
	emailKey := "forgot-email:" + strings.ToLower(strings.TrimSpace(email))
	if !s.limiter.Allow(ipKey) || !s.limiter.Allow(emailKey) {
		return ErrRateLimited
	}
	s.limiter.Fail(ipKey)
	s.limiter.Fail(emailKey)
	if _, err := normaliseEmail(email); err != nil {
		return err
	}
	if !s.ResetAvailable(ctx) {
		s.log.Warn("password reset asked for, but email isn't set up; use `flexibuckets reset-password <email>`")
		return nil
	}
	ctx = context.WithoutCancel(ctx)
	go func() {
		u, err := s.store.UserByEmail(ctx, strings.TrimSpace(email))
		if errors.Is(err, ErrNotFound) {
			return
		}
		if err != nil {
			s.log.Error("password reset lookup failed", "err", err)
			return
		}
		token, id := NewToken()
		now := s.now().UTC()
		if err := s.store.CreatePasswordReset(ctx, id, u.ID, now, now.Add(s.resetTTL)); err != nil {
			s.log.Error("password reset not saved", "err", err)
			return
		}
		// The token is in the fragment, so it isn't sent to the server or
		// leaked in Referer when the page loads.
		link := s.siteURL() + "/reset-password#token=" + token
		if err := s.mailer.SendPasswordReset(ctx, u.Email, u.Name, link, s.resetTTL); err != nil {
			s.log.Error("password reset email failed", "user", u.ID, "err", err)
			return
		}
		s.log.Info("password reset email sent", "user", u.ID)
	}()
	return nil
}

// ResetPassword sets a new password with a reset link's token and signs
// the user out everywhere.
func (s *Service) ResetPassword(ctx context.Context, token, password string, meta ClientMeta) error {
	if err := checkNewPassword(password); err != nil {
		return err
	}
	if token == "" || len(token) > 128 {
		return ErrBadResetToken
	}
	userID, err := s.store.ConsumePasswordReset(ctx, tokenID(token), s.now().UTC())
	if errors.Is(err, ErrNotFound) {
		return ErrBadResetToken
	}
	if err != nil {
		return err
	}
	if err := s.setPassword(ctx, userID, password, ""); err != nil {
		return err
	}
	s.audit(ctx, userID, "USER_PASSWORD_RESET", meta)
	return nil
}

// ChangePassword checks the current password, sets a new one and signs
// out every other session. sessionToken is the caller's own cookie.
func (s *Service) ChangePassword(ctx context.Context, userID, sessionToken, current, next string, meta ClientMeta) error {
	key := "change:" + userID
	if !s.limiter.Allow(key) {
		return ErrRateLimited
	}
	if err := checkNewPassword(next); err != nil {
		return err
	}
	u, err := s.store.UserByID(ctx, userID)
	if err != nil {
		return err
	}
	if u.PasswordHash == "" || !crypto.CheckPassword(u.PasswordHash, current) {
		s.limiter.Fail(key)
		return &ValidationError{"Your current password is wrong"}
	}
	s.limiter.Reset(key)
	keep := ""
	if sessionToken != "" {
		keep = tokenID(sessionToken)
	}
	if err := s.setPassword(ctx, userID, next, keep); err != nil {
		return err
	}
	s.audit(ctx, userID, "USER_PASSWORD_CHANGE", meta)
	return nil
}

func (s *Service) setPassword(ctx context.Context, userID, password, keepSession string) error {
	hash, err := crypto.HashPassword(password)
	if err != nil {
		return err
	}
	if err := s.store.SetPassword(ctx, userID, hash); err != nil {
		return err
	}
	return s.store.DeleteUserSessions(ctx, userID, keepSession)
}

const tempAlphabet = "abcdefghjkmnpqrstuvwxyzABCDEFGHJKMNPQRSTUVWXYZ23456789"

// AdminResetPassword gives the account a random password and signs it out
// everywhere: the way back in when email isn't set up. It is meant for the
// command line, run by whoever runs the server.
func (s *Service) AdminResetPassword(ctx context.Context, email string) (string, error) {
	u, err := s.store.UserByEmail(ctx, strings.TrimSpace(email))
	if err != nil {
		return "", err
	}
	pw := make([]byte, 20)
	var b [1]byte
	for i := 0; i < len(pw); {
		if _, err := rand.Read(b[:]); err != nil {
			return "", err
		}
		if int(b[0]) < 256-256%len(tempAlphabet) {
			pw[i] = tempAlphabet[int(b[0])%len(tempAlphabet)]
			i++
		}
	}
	if err := s.setPassword(ctx, u.ID, string(pw), ""); err != nil {
		return "", err
	}
	s.audit(ctx, u.ID, "USER_PASSWORD_RESET", ClientMeta{UserAgent: "flexibuckets reset-password"})
	return string(pw), nil
}

func (s *Service) siteURL() string {
	if s.publicFn != nil {
		return strings.TrimRight(s.publicFn(), "/")
	}
	return s.publicURL
}
