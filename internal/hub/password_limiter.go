// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"context"
	"sync"
	"time"
)

const (
	signInFailureLimit  = 5
	signInFailureWindow = 15 * time.Minute
	signInLockout       = 15 * time.Minute
	globalFailureLimit  = 60
	globalFailureWindow = time.Minute
	globalFailureDelay  = 2 * time.Second
	// maxLimiterEntries bounds memory when an attacker sprays usernames. Past
	// it, new names are not tracked individually; the Hub-wide limit still applies.
	maxLimiterEntries = 10000
)

type failureRecord struct {
	count       int
	first       time.Time
	lockedUntil time.Time
}

// signInLimiter throttles password and setup-code guesses. It is keyed by the
// lowercased username, never by client address: behind the loopback proxy
// every request comes from 127.0.0.1 and X-Forwarded-For is not trusted.
// The zero value is ready to use.
type signInLimiter struct {
	mu          sync.Mutex
	entries     map[string]*failureRecord
	globalStart time.Time
	globalCount int
	lastSweep   time.Time
	// delay pauses a request once the Hub-wide limit is exceeded. Tests replace it.
	delay func(context.Context, time.Duration)
}

// locked reports whether key is refused at now.
func (l *signInLimiter) locked(key string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	rec := l.entries[key]
	return rec != nil && now.Before(rec.lockedUntil)
}

// throttle sleeps for a fixed delay while the Hub-wide failure rate is over its cap.
func (l *signInLimiter) throttle(ctx context.Context, now time.Time) {
	l.mu.Lock()
	over := now.Sub(l.globalStart) < globalFailureWindow && l.globalCount >= globalFailureLimit
	delay := l.delay
	l.mu.Unlock()
	if !over {
		return
	}
	if delay == nil {
		delay = sleepContext
	}
	delay(ctx, globalFailureDelay)
}

// fail records a failed attempt for key.
func (l *signInLimiter) fail(key string, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if now.Sub(l.globalStart) >= globalFailureWindow {
		l.globalStart, l.globalCount = now, 0
	}
	l.globalCount++
	if l.entries == nil {
		l.entries = make(map[string]*failureRecord)
	}
	if now.Sub(l.lastSweep) >= signInFailureWindow {
		l.evict(now)
		l.lastSweep = now
	}
	rec := l.entries[key]
	if rec == nil {
		if len(l.entries) >= maxLimiterEntries {
			l.evict(now)
			if len(l.entries) >= maxLimiterEntries {
				return
			}
		}
		rec = &failureRecord{first: now}
		l.entries[key] = rec
	}
	if now.Sub(rec.first) >= signInFailureWindow {
		rec.count, rec.first = 0, now
	}
	rec.count++
	if rec.count >= signInFailureLimit {
		rec.lockedUntil = now.Add(signInLockout)
		rec.count, rec.first = 0, now
	}
}

// succeed clears the counter for key.
func (l *signInLimiter) succeed(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.entries, key)
}

// evict drops entries whose window and lockout have both passed. Callers hold mu.
func (l *signInLimiter) evict(now time.Time) {
	for key, rec := range l.entries {
		if now.Sub(rec.first) >= signInFailureWindow && !now.Before(rec.lockedUntil) {
			delete(l.entries, key)
		}
	}
}

func sleepContext(ctx context.Context, d time.Duration) {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-ctx.Done():
	}
}
