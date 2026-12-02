// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestClientKey(t *testing.T) {
	tests := []struct {
		name       string
		remoteAddr string
		forwarded  []string
		want       string
	}{
		{name: "uses the address the proxy appended", remoteAddr: "127.0.0.1:5000", forwarded: []string{"203.0.113.9"}, want: "203.0.113.9"},
		{name: "ignores addresses the client put first", remoteAddr: "127.0.0.1:5000", forwarded: []string{"198.51.100.1, 203.0.113.9"}, want: "203.0.113.9"},
		{name: "reads the last of several headers", remoteAddr: "127.0.0.1:5000", forwarded: []string{"198.51.100.1", " 203.0.113.9 "}, want: "203.0.113.9"},
		{name: "groups IPv6 clients by /64", remoteAddr: "[::1]:5000", forwarded: []string{"2001:db8:1:2:aaaa::1"}, want: "2001:db8:1:2::/64"},
		{name: "keeps IPv4-mapped IPv6 as IPv4", remoteAddr: "127.0.0.1:5000", forwarded: []string{"::ffff:203.0.113.9"}, want: "203.0.113.9"},
		{name: "falls back to the peer without the header", remoteAddr: "127.0.0.1:5000", want: "127.0.0.1"},
		{name: "falls back to the peer for a malformed header", remoteAddr: "127.0.0.1:5000", forwarded: []string{"not-an-address"}, want: "127.0.0.1"},
		{name: "does not trust the header from a remote peer", remoteAddr: "198.51.100.7:5000", forwarded: []string{"203.0.113.9"}, want: "198.51.100.7"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/", nil)
			req.RemoteAddr = tc.remoteAddr
			for _, v := range tc.forwarded {
				req.Header.Add("X-Forwarded-For", v)
			}
			if got := clientKey(req, true); got != tc.want {
				t.Fatalf("clientKey = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestBeginCLIGrantLimits(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(5000, 0)

	t.Run("one client cannot hold more than its share", func(t *testing.T) {
		db := openIdentityTestDB(t)
		for i := 0; i < cliGrantsPerClient; i++ {
			if _, err := beginCLIGrant(ctx, db, "Terminal", "203.0.113.9", now); err != nil {
				t.Fatalf("grant %d: %v", i, err)
			}
		}
		if _, err := beginCLIGrant(ctx, db, "Terminal", "203.0.113.9", now); !errors.Is(err, errCLIClientLimit) {
			t.Fatalf("grant past the client limit: %v", err)
		}
		if _, err := beginCLIGrant(ctx, db, "Terminal", "198.51.100.1", now); err != nil {
			t.Fatalf("another client was refused: %v", err)
		}
		if _, err := beginCLIGrant(ctx, db, "Terminal", "203.0.113.9", now.Add(cliGrantLifetime)); err != nil {
			t.Fatalf("client still refused after its grants expired: %v", err)
		}
	})

	t.Run("a claimed grant frees its slot", func(t *testing.T) {
		db := openIdentityTestDB(t)
		member, err := admitHubMember(ctx, db, "https://issuer.example", "member", "member")
		if err != nil {
			t.Fatal(err)
		}
		var first cliGrant
		for i := 0; i < cliGrantsPerClient; i++ {
			grant, err := beginCLIGrant(ctx, db, "Terminal", "203.0.113.9", now)
			if err != nil {
				t.Fatal(err)
			}
			if i == 0 {
				first = grant
			}
		}
		if err := approveCLIGrant(ctx, db, first.userCode, member, now); err != nil {
			t.Fatal(err)
		}
		if _, err := claimCLIGrant(ctx, db, first.deviceCode, now.Add(cliPollInterval)); err != nil {
			t.Fatal(err)
		}
		if _, err := beginCLIGrant(ctx, db, "Terminal", "203.0.113.9", now.Add(cliPollInterval)); err != nil {
			t.Fatalf("slot not freed by a claimed grant: %v", err)
		}
	})

	t.Run("the Hub-wide cap still applies across clients", func(t *testing.T) {
		db := openIdentityTestDB(t)
		for i := 0; i < cliGrantsPending; i++ {
			client := fmt.Sprintf("203.0.113.%d", i/cliGrantsPerClient)
			if _, err := beginCLIGrant(ctx, db, "Terminal", client, now); err != nil {
				t.Fatalf("grant %d: %v", i, err)
			}
		}
		if _, err := beginCLIGrant(ctx, db, "Terminal", "198.51.100.200", now); !errors.Is(err, errCLIGrantLimit) {
			t.Fatalf("grant past the Hub-wide cap: %v", err)
		}
	})
}

func TestBeginCLISignInLimitsPerClient(t *testing.T) {
	h := newTestHub(t)
	h.db = openIdentityTestDB(t)
	h.local = false
	h.accounts = &hubAccounts{origin: "https://hub.example", host: "hub.example"}
	begin := func(client string) int {
		req := httptest.NewRequest(http.MethodPost, "/auth/device/begin", strings.NewReader(`{"Label":"Laptop"}`))
		req.Host = "hub.example"
		req.RemoteAddr = "127.0.0.1:40000"
		req.Header.Set("X-Forwarded-Proto", "https")
		req.Header.Set("X-Forwarded-For", "10.9.9.9, "+client)
		rec := httptest.NewRecorder()
		h.beginCLISignIn(rec, req)
		return rec.Code
	}
	for i := 0; i < cliGrantsPerClient; i++ {
		if code := begin("203.0.113.9"); code != http.StatusCreated {
			t.Fatalf("sign-in %d: %d", i, code)
		}
	}
	if code := begin("203.0.113.9"); code != http.StatusTooManyRequests {
		t.Fatalf("sign-in past the client limit: %d", code)
	}
	if code := begin("198.51.100.1"); code != http.StatusCreated {
		t.Fatalf("another client: %d", code)
	}
}
