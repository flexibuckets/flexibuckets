package auth_test

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/flexibuckets/flexibuckets/server/internal/auth"
)

type auditRow struct{ userID, action, ip string }

// fakeStore is an in-memory auth.Store for handler tests.
type fakeStore struct {
	mu             sync.Mutex
	users          map[string]auth.User
	sessions       map[string]auth.Session
	apiKeys        map[string]string // hash -> userID
	signupsAllowed bool
	audits         []auditRow
	resets         map[string]fakeReset
}

func newFakeStore() *fakeStore {
	return &fakeStore{users: map[string]auth.User{}, sessions: map[string]auth.Session{}, apiKeys: map[string]string{}}
}

func (f *fakeStore) UserByEmail(_ context.Context, email string) (auth.User, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, u := range f.users {
		if u.Email == email {
			return u, nil
		}
	}
	for _, u := range f.users {
		if strings.EqualFold(u.Email, email) {
			return u, nil
		}
	}
	return auth.User{}, auth.ErrNotFound
}

func (f *fakeStore) UserByID(_ context.Context, id string) (auth.User, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	u, ok := f.users[id]
	if !ok {
		return auth.User{}, auth.ErrNotFound
	}
	return u, nil
}

func (f *fakeStore) CreateUser(_ context.Context, nu auth.NewUser, policy auth.AdminPolicy) (auth.User, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	isAdmin, err := policy(len(f.users), f.signupsAllowed)
	if err != nil {
		return auth.User{}, err
	}
	for _, u := range f.users {
		if strings.EqualFold(u.Email, nu.Email) {
			return auth.User{}, auth.ErrEmailTaken
		}
	}
	u := auth.User{ID: nu.ID, Email: nu.Email, Name: nu.Name, IsAdmin: isAdmin, PasswordHash: nu.PasswordHash}
	f.users[u.ID] = u
	return u, nil
}

func (f *fakeStore) SetupState(context.Context) (int, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.users), f.signupsAllowed, nil
}

func (f *fakeStore) CreateSession(_ context.Context, s auth.Session) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sessions[s.ID] = s
	return nil
}

func (f *fakeStore) SessionByID(_ context.Context, id string, now time.Time) (auth.Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.sessions[id]
	if !ok || !s.ExpiresAt.After(now) {
		return auth.Session{}, auth.ErrNotFound
	}
	return s, nil
}

func (f *fakeStore) TouchSession(_ context.Context, id string, lastSeen, expires time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := f.sessions[id]
	s.LastSeenAt, s.ExpiresAt = lastSeen, expires
	f.sessions[id] = s
	return nil
}

func (f *fakeStore) DeleteSession(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.sessions, id)
	return nil
}

func (f *fakeStore) DeleteExpiredSessions(_ context.Context, now time.Time) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var n int64
	for id, s := range f.sessions {
		if !s.ExpiresAt.After(now) {
			delete(f.sessions, id)
			n++
		}
	}
	return n, nil
}

func (f *fakeStore) UserByAPIKeyHash(ctx context.Context, hash string) (auth.User, auth.APIKey, error) {
	f.mu.Lock()
	uid, ok := f.apiKeys[hash]
	f.mu.Unlock()
	if !ok {
		return auth.User{}, auth.APIKey{}, auth.ErrNotFound
	}
	u, err := f.UserByID(ctx, uid)
	return u, auth.APIKey{ID: "key-" + uid}, err
}

func (f *fakeStore) Audit(_ context.Context, userID, action string, meta auth.ClientMeta) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.audits = append(f.audits, auditRow{userID, action, meta.IP})
	return nil
}

func (f *fakeStore) SetName(_ context.Context, userID, name string) (auth.User, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	u, ok := f.users[userID]
	if !ok {
		return auth.User{}, auth.ErrNotFound
	}
	u.Name = name
	f.users[userID] = u
	return u, nil
}

func (f *fakeStore) SetPassword(_ context.Context, userID, hash string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	u, ok := f.users[userID]
	if !ok {
		return auth.ErrNotFound
	}
	u.PasswordHash = hash
	f.users[userID] = u
	return nil
}

func (f *fakeStore) DeleteUserSessions(_ context.Context, userID, keepID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for id, s := range f.sessions {
		if s.UserID == userID && id != keepID {
			delete(f.sessions, id)
		}
	}
	return nil
}

func (f *fakeStore) CreatePasswordReset(_ context.Context, id, userID string, _, expires time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.resets == nil {
		f.resets = map[string]fakeReset{}
	}
	f.resets[id] = fakeReset{userID, expires}
	return nil
}

func (f *fakeStore) ConsumePasswordReset(_ context.Context, id string, now time.Time) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.resets[id]
	if !ok || !now.Before(r.expires) {
		return "", auth.ErrNotFound
	}
	for k, x := range f.resets {
		if x.userID == r.userID {
			delete(f.resets, k)
		}
	}
	return r.userID, nil
}

type fakeReset struct {
	userID  string
	expires time.Time
}

func (f *fakeStore) sessionCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.sessions)
}
