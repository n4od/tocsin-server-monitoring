package auth

import (
	"sync"
	"time"
)

// Limiter is an in-memory failed-login limiter keyed by client and username.
// Lock state is intentionally not persisted: a restart clears lockouts, and
// the audit log still records why they happened.
type Limiter struct {
	mu      sync.Mutex
	entries map[string]*attempt
	max     int
	window  time.Duration
	lockout time.Duration
	now     func() time.Time
}

type attempt struct {
	windowStart time.Time
	failures    int
	lockedUntil time.Time
}

// NewLimiter builds a limiter. max <= 0 disables limiting.
func NewLimiter(max int, window, lockout time.Duration) *Limiter {
	if window <= 0 {
		window = 15 * time.Minute
	}
	if lockout <= 0 {
		lockout = 15 * time.Minute
	}
	return &Limiter{
		entries: make(map[string]*attempt),
		max:     max,
		window:  window,
		lockout: lockout,
		now:     time.Now,
	}
}

// Check reports whether an attempt is allowed and, when it is not, how long
// the caller should wait before retrying.
func (l *Limiter) Check(key string) (bool, time.Duration) {
	if l == nil || l.max <= 0 {
		return true, 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	a := l.entries[key]
	if a == nil {
		return true, 0
	}
	if !a.lockedUntil.IsZero() && now.Before(a.lockedUntil) {
		return false, a.lockedUntil.Sub(now)
	}
	if !a.lockedUntil.IsZero() {
		delete(l.entries, key)
		return true, 0
	}
	if now.Sub(a.windowStart) >= l.window {
		delete(l.entries, key)
		return true, 0
	}
	return a.failures < l.max, 0
}

// Fail records a failed attempt and starts a lockout when the threshold is
// reached.
func (l *Limiter) Fail(key string) {
	if l == nil || l.max <= 0 {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	a := l.entries[key]
	if a == nil || now.Sub(a.windowStart) >= l.window {
		a = &attempt{windowStart: now}
		l.entries[key] = a
	}
	a.failures++
	if a.failures >= l.max {
		a.lockedUntil = now.Add(l.lockout)
	}
	l.pruneLocked(now)
}

// Reset clears failures after a successful login.
func (l *Limiter) Reset(key string) {
	if l == nil {
		return
	}
	l.mu.Lock()
	delete(l.entries, key)
	l.mu.Unlock()
}

// pruneLocked drops stale entries. The caller holds l.mu.
func (l *Limiter) pruneLocked(now time.Time) {
	if len(l.entries) < 1024 {
		return
	}
	for key, a := range l.entries {
		if a.lockedUntil.IsZero() && now.Sub(a.windowStart) >= l.window {
			delete(l.entries, key)
		} else if !a.lockedUntil.IsZero() && now.After(a.lockedUntil) {
			delete(l.entries, key)
		}
	}
}
