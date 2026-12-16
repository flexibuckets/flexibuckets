package auth

import (
	"context"
	"errors"
	"time"
)

var (
	ErrNotFound    = errors.New("auth: not found")
	ErrEmailTaken  = errors.New("auth: email already registered")
	ErrSignupsOff  = errors.New("auth: signups are disabled")
	ErrBadLogin    = errors.New("auth: invalid email or password")
	ErrRateLimited = errors.New("auth: too many attempts")
)

// User is the part of the v1 "User" row that auth needs.
type User struct {
	ID           string `json:"id"`
	Email        string `json:"email"`
	Name         string `json:"name,omitempty"`
	Image        string `json:"image,omitempty"`
	IsAdmin      bool   `json:"isAdmin"`
	PasswordHash string `json:"-"`
}

// APIKey is what a request learns about the key it was sent with.
type APIKey struct {
	ID       string
	ReadOnly bool
}

type NewUser struct {
	ID           string
	Email        string
	Name         string
	PasswordHash string
}

type Session struct {
	ID         string // sha256 hex of the token
	UserID     string
	ExpiresAt  time.Time
	LastSeenAt time.Time
	UserAgent  string
	IP         string
}

// ClientMeta describes the request for sessions and audit rows.
type ClientMeta struct {
	IP        string
	UserAgent string
}

// AdminPolicy decides, inside the store's locked transaction, whether a new
// user may sign up and whether they become admin.
type AdminPolicy func(userCount int, signupsAllowed bool) (isAdmin bool, err error)

// Store is the database access auth needs. pgStore implements it; tests use
// a fake.
type Store interface {
	UserByEmail(ctx context.Context, email string) (User, error)
	UserByID(ctx context.Context, id string) (User, error)
	// CreateUser counts users, reads Settings.allowSignups, asks policy and
	// inserts, all under one lock so two first-run signups can't both be admin.
	CreateUser(ctx context.Context, u NewUser, policy AdminPolicy) (User, error)
	SetupState(ctx context.Context) (userCount int, signupsAllowed bool, err error)

	CreateSession(ctx context.Context, s Session) error
	// SessionByID returns ErrNotFound for missing or expired sessions.
	SessionByID(ctx context.Context, id string, now time.Time) (Session, error)
	TouchSession(ctx context.Context, id string, lastSeen, expires time.Time) error
	DeleteSession(ctx context.Context, id string) error
	DeleteExpiredSessions(ctx context.Context, now time.Time) (int64, error)

	// UserByAPIKeyHash looks up a live (unexpired) ApiKey.hashedKey and
	// records lastUsedAt, at most once a minute.
	UserByAPIKeyHash(ctx context.Context, hash string) (User, APIKey, error)

	// SetName changes the user's display name ("" clears it).
	SetName(ctx context.Context, userID, name string) (User, error)
	// SetPassword stores a new bcrypt hash.
	SetPassword(ctx context.Context, userID, hash string) error
	// DeleteUserSessions signs a user out everywhere except keepID ("" for
	// everywhere).
	DeleteUserSessions(ctx context.Context, userID, keepID string) error
	CreatePasswordReset(ctx context.Context, id, userID string, created, expires time.Time) error
	// ConsumePasswordReset removes an unexpired reset and every other reset
	// of its user, and returns the user. ErrNotFound if there is none.
	ConsumePasswordReset(ctx context.Context, id string, now time.Time) (string, error)

	// Audit writes an AuditLog row. action is a v1 AuditAction value.
	Audit(ctx context.Context, userID, action string, meta ClientMeta) error
}
