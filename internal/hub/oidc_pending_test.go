// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestPendingOIDCIsBrowserBoundAndSingleUse(t *testing.T) {
	var pending pendingOIDCRequests
	request := oidcRequest{state: "fixture-state", nonce: "fixture-nonce", verifier: "fixture-verifier", device: true}
	now := time.Unix(2000, 0)
	cookie, err := pending.add(request, now)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(cookie, request.verifier) || strings.Contains(cookie, request.nonce) {
		t.Fatal("pending cookie exposes the PKCE verifier or nonce")
	}
	other, err := pending.add(oidcRequest{state: "other-state", nonce: "n", verifier: "v"}, now)
	if err != nil {
		t.Fatal(err)
	}
	var restarted pendingOIDCRequests
	tampered := []byte(cookie)
	tampered[len(tampered)/2] ^= 1
	for _, tc := range []struct {
		name, state, cookie string
		at                  time.Time
		store               *pendingOIDCRequests
	}{
		{"rejects another browser's request", request.state, other, now, &pending},
		{"rejects a mismatched state", "wrong-state", cookie, now, &pending},
		{"rejects a tampered cookie", request.state, string(tampered), now, &pending},
		{"rejects an expired request", request.state, cookie, now.Add(oidcRequestLifetime), &pending},
		{"rejects a request sealed before a Hub restart", request.state, cookie, now, &restarted},
		{"rejects garbage", request.state, "not-a-cookie", now, &pending},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := tc.store.take(tc.state, tc.cookie, tc.at); !errors.Is(err, errHubCredential) {
				t.Fatalf("take() error = %v, want errHubCredential", err)
			}
		})
	}

	got, err := pending.take(request.state, cookie, now)
	if err != nil || got != request {
		t.Fatalf("take() = %+v, %v; want the sealed request", got, err)
	}
	var successes atomic.Int64
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if pending.complete(request.state, now) {
				successes.Add(1)
			}
		})
	}
	wg.Wait()
	if successes.Load() != 1 {
		t.Fatalf("completed sign-ins: %d, want 1", successes.Load())
	}
	if _, err := pending.take(request.state, cookie, now); !errors.Is(err, errHubCredential) {
		t.Fatalf("replayed a completed sign-in: %v", err)
	}
}

func TestPendingOIDCManyStartsDoNotBlockSignIn(t *testing.T) {
	var pending pendingOIDCRequests
	now := time.Unix(2000, 0)
	for i := range 10_000 {
		state := "flood-" + strings.Repeat("x", i%7)
		if _, err := pending.add(oidcRequest{state: state, nonce: "n", verifier: "v"}, now); err != nil {
			t.Fatalf("sign-in start %d failed: %v", i, err)
		}
	}
	request := oidcRequest{state: "real-state", nonce: "real-nonce", verifier: "real-verifier"}
	cookie, err := pending.add(request, now)
	if err != nil {
		t.Fatalf("a real sign-in could not start after a flood: %v", err)
	}
	if got, err := pending.take(request.state, cookie, now.Add(time.Minute)); err != nil || got != request {
		t.Fatalf("take() = %+v, %v; want the real request", got, err)
	}
	if len(pending.used) != 0 {
		t.Fatalf("sign-in starts left %d server-side records", len(pending.used))
	}
}
