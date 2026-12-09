// Package ratelimit limits the failed attempts of a client, such as codes
// guessed, so that secrets cannot be found by trying them all.
package ratelimit

import (
	"sync"
	"time"

	"feldrise.com/balade/pkg/clock"
)

// AttemptLimiter counts the failed attempts of each key in a sliding window,
// in memory: the API runs as a single instance, and a restart forgets them.
type AttemptLimiter struct {
	clock  clock.Clock
	limit  int
	window time.Duration

	mu       sync.Mutex
	failures map[string][]time.Time
	recorded int
}

// NewAttemptLimiter returns a limiter that blocks a key once it failed limit
// times within window, until the oldest of them is older than window.
func NewAttemptLimiter(clock clock.Clock, limit int, window time.Duration) *AttemptLimiter {
	return &AttemptLimiter{clock: clock, limit: limit, window: window, failures: map[string][]time.Time{}}
}

// Blocked tells whether the key failed too often lately to try again.
func (l *AttemptLimiter) Blocked(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()

	return len(l.recent(key, l.clock.Now())) >= l.limit
}

// RecordFailure records a failed attempt of the key.
func (l *AttemptLimiter) RecordFailure(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.record(key, l.clock.Now())
}

// Admit records an attempt of the key and tells whether it may go on, in one
// step: for attempts that count whatever their outcome, it keeps concurrent
// attempts near the limit from all passing a separate Blocked check. A refused
// attempt is not recorded.
func (l *AttemptLimiter) Admit(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.clock.Now()
	if len(l.recent(key, now)) >= l.limit {
		return false
	}
	l.record(key, now)
	return true
}

// record records an attempt of the key at now. The caller holds the lock.
func (l *AttemptLimiter) record(key string, now time.Time) {
	l.failures[key] = append(l.recent(key, now), now)

	// Forgets, from time to time, the keys that no longer failed lately.
	l.recorded++
	if l.recorded%256 == 0 {
		for other := range l.failures {
			l.recent(other, now)
		}
	}
}

// recent returns the failures of the key within the window before now, and
// forgets the older ones.
func (l *AttemptLimiter) recent(key string, now time.Time) []time.Time {
	failures := l.failures[key]
	kept := 0
	for kept < len(failures) && !failures[kept].After(now.Add(-l.window)) {
		kept++
	}
	failures = failures[kept:]
	if len(failures) == 0 {
		delete(l.failures, key)
		return nil
	}
	l.failures[key] = failures
	return failures
}
