// Package ratelimit counts failed attempts per key, e.g. bad logins or
// guesses at share-link tokens.
package ratelimit

import (
	"sync"
	"time"
)

// Limiter counts failed attempts per key in a fixed window. In-memory is
// enough for a single self-hosted server; it resets on restart.
type Limiter struct {
	mu     sync.Mutex
	max    int
	window time.Duration
	now    func() time.Time
	hits   map[string]*window
}

type window struct {
	start time.Time
	fails int
}

// New allows max failures per key within each window w.
func New(max int, w time.Duration, now func() time.Time) *Limiter {
	if now == nil {
		now = time.Now
	}
	return &Limiter{max: max, window: w, now: now, hits: map[string]*window{}}
}

// Allow reports whether key is under its failure limit.
func (l *Limiter) Allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	w := l.hits[key]
	if w == nil || l.now().Sub(w.start) >= l.window {
		return true
	}
	return w.fails < l.max
}

// Fail records a failure for key.
func (l *Limiter) Fail(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	w := l.hits[key]
	if w == nil || now.Sub(w.start) >= l.window {
		if len(l.hits) >= maxTrackedKeys {
			l.sweepLocked(now)
		}
		w = &window{start: now}
		l.hits[key] = w
	}
	w.fails++
}

// Reset forgets key, e.g. after a successful login.
func (l *Limiter) Reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.hits, key)
}

// Sweep drops expired windows so the map can't grow without bound.
func (l *Limiter) Sweep() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sweepLocked(l.now())
}

// maxTrackedKeys bounds memory between sweeps under a spray of bad logins.
const maxTrackedKeys = 100_000

func (l *Limiter) sweepLocked(now time.Time) {
	for k, w := range l.hits {
		if now.Sub(w.start) >= l.window {
			delete(l.hits, k)
		}
	}
}
