// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestSignInLimiter(t *testing.T) {
	start := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	failTimes := func(l *signInLimiter, key string, n int, at time.Time) {
		for range n {
			l.fail(key, at)
		}
	}
	tests := []struct {
		name   string
		run    func(*signInLimiter)
		at     time.Time
		locked bool
	}{
		{name: "allows four failures", run: func(l *signInLimiter) { failTimes(l, "alice", 4, start) }, at: start},
		{name: "locks after five failures", run: func(l *signInLimiter) { failTimes(l, "alice", 5, start) }, at: start, locked: true},
		{name: "lockout lasts fifteen minutes", run: func(l *signInLimiter) { failTimes(l, "alice", 5, start) },
			at: start.Add(14 * time.Minute), locked: true},
		{name: "lockout ends after fifteen minutes", run: func(l *signInLimiter) { failTimes(l, "alice", 5, start) },
			at: start.Add(15 * time.Minute)},
		{name: "failures outside the window do not add up", run: func(l *signInLimiter) {
			failTimes(l, "alice", 4, start)
			failTimes(l, "alice", 1, start.Add(16*time.Minute))
		}, at: start.Add(16 * time.Minute)},
		{name: "success clears the counter", run: func(l *signInLimiter) {
			failTimes(l, "alice", 4, start)
			l.succeed("alice")
			failTimes(l, "alice", 1, start)
		}, at: start},
		{name: "another username is not affected", run: func(l *signInLimiter) { failTimes(l, "bob", 5, start) }, at: start},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var l signInLimiter
			tc.run(&l)
			if got := l.locked("alice", tc.at); got != tc.locked {
				t.Fatalf("locked = %v, want %v", got, tc.locked)
			}
		})
	}
}

func TestSignInLimiterGlobalThrottle(t *testing.T) {
	start := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	var delays int
	l := signInLimiter{delay: func(context.Context, time.Duration) { delays++ }}
	for i := range globalFailureLimit - 1 {
		l.fail(fmt.Sprintf("user%d", i), start)
	}
	l.throttle(context.Background(), start)
	if delays != 0 {
		t.Fatal("throttled below the Hub-wide limit")
	}
	l.fail("one-more", start)
	l.throttle(context.Background(), start)
	if delays != 1 {
		t.Fatal("did not slow down past the Hub-wide limit")
	}
	l.throttle(context.Background(), start.Add(globalFailureWindow))
	if delays != 1 {
		t.Fatal("kept slowing down after the window passed")
	}
}

func TestSignInLimiterBoundsMemory(t *testing.T) {
	start := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	var l signInLimiter
	for i := range maxLimiterEntries + 50 {
		l.fail(fmt.Sprintf("spray%d", i), start)
	}
	if len(l.entries) > maxLimiterEntries {
		t.Fatalf("limiter holds %d entries, cap %d", len(l.entries), maxLimiterEntries)
	}
	later := start.Add(signInFailureWindow + time.Second)
	l.fail("fresh", later)
	if len(l.entries) != 1 {
		t.Fatalf("expired entries were not evicted: %d remain", len(l.entries))
	}
}
