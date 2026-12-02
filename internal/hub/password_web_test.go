// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestEnablePasswordAccountsOwnerStates(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name     string
		prepare  func(*testing.T, *Hub)
		wantCode bool
		wantErr  string
	}{
		{name: "prints a setup code without an owner", wantCode: true},
		{name: "starts without a code once a password owner exists", prepare: func(t *testing.T, h *Hub) {
			if _, err := createPasswordOwner(ctx, h.db, "owner", "$argon2id$v=19$m=1024,t=1,p=1$x$y", time.Now()); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "refuses a Hub whose owner is an OIDC account", prepare: func(t *testing.T, h *Hub) {
			if err := bootstrapHubOwner(ctx, h.db, "https://issuer.example", "owner-subject"); err != nil {
				t.Fatal(err)
			}
		}, wantErr: "OpenID Connect"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := NewHub(openIdentityTestDB(t), nil, nil, "fixture")
			if tc.prepare != nil {
				tc.prepare(t, h)
			}
			start, err := h.EnablePasswordAccounts(ctx, "https://hub.example")
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("EnablePasswordAccounts() error = %v, want %q", err, tc.wantErr)
				}
				return
			}
			if err != nil || (start.SetupCode != "") != tc.wantCode {
				t.Fatalf("EnablePasswordAccounts() = %+v, %v", start, err)
			}
			if tc.wantCode && len(start.SetupCode) != 14 {
				t.Fatalf("setup code %q is not XXXX-XXXX-XXXX", start.SetupCode)
			}
			if h.accounts.provider != nil || h.accounts.issuer != passwordIssuer {
				t.Fatal("password mode also configured OpenID Connect")
			}
		})
	}
	t.Run("requires an HTTPS origin", func(t *testing.T) {
		h := NewHub(openIdentityTestDB(t), nil, nil, "fixture")
		if _, err := h.EnablePasswordAccounts(ctx, "http://hub.example"); err == nil {
			t.Fatal("accepted a plaintext origin")
		}
	})
}

func TestPasswordSetup(t *testing.T) {
	setupForm := func(code string) url.Values {
		return url.Values{"code": {code}, "username": {"owner"}, "password": {ownerPassword}, "confirm": {ownerPassword}}
	}
	t.Run("login redirects to setup until an owner exists", func(t *testing.T) {
		f := newPasswordHub(t)
		if got := f.get(f.browser(), "/login"); got.status != http.StatusSeeOther || got.location != "/setup" {
			t.Fatalf("GET /login = HTTP %d to %q", got.status, got.location)
		}
		if got := f.get(f.browser(), "/setup"); got.status != http.StatusOK || !strings.Contains(got.body, `name="code"`) {
			t.Fatalf("GET /setup = HTTP %d", got.status)
		}
	})
	t.Run("requires the setup code", func(t *testing.T) {
		f := newPasswordHub(t)
		for _, code := range []string{"", "AAAA-BBBB-CCCC"} {
			got := f.post(f.browser(), "/setup", setupForm(code))
			if got.status != http.StatusUnauthorized || strings.Contains(got.body, f.setupCode) {
				t.Fatalf("setup with code %q = HTTP %d", code, got.status)
			}
		}
		if anyOwner, _, _ := hubOwnerState(context.Background(), f.db); anyOwner {
			t.Fatal("a wrong code created an owner")
		}
	})
	t.Run("rate limits wrong codes", func(t *testing.T) {
		f := newPasswordHub(t)
		for range signInFailureLimit {
			f.post(f.browser(), "/setup", setupForm("AAAA-BBBB-CCCC"))
		}
		if got := f.post(f.browser(), "/setup", setupForm(f.setupCode)); got.status != http.StatusTooManyRequests {
			t.Fatalf("setup after repeated wrong codes = HTTP %d", got.status)
		}
	})
	t.Run("invalid input keeps the code usable", func(t *testing.T) {
		f := newPasswordHub(t)
		form := setupForm(f.setupCode)
		form.Set("confirm", "something else entirely")
		if got := f.post(f.browser(), "/setup", form); got.status != http.StatusBadRequest {
			t.Fatalf("mismatched confirmation = HTTP %d", got.status)
		}
		f.setupOwner()
	})
	t.Run("accepts lowercase code without dashes", func(t *testing.T) {
		f := newPasswordHub(t)
		f.setupCode = strings.ToLower(strings.ReplaceAll(f.setupCode, "-", ""))
		f.setupOwner()
	})
	t.Run("is single use and closes once an owner exists", func(t *testing.T) {
		f := newPasswordHub(t)
		owner := f.setupOwner()
		if got := f.get(owner, "/"); got.status != http.StatusOK {
			t.Fatalf("owner dashboard = HTTP %d", got.status)
		}
		second := setupForm(f.setupCode)
		second.Set("username", "intruder")
		if got := f.post(f.browser(), "/setup", second); got.status != http.StatusSeeOther || got.location != "/login" {
			t.Fatalf("second setup = HTTP %d to %q", got.status, got.location)
		}
		if got := f.get(f.browser(), "/setup"); got.status != http.StatusSeeOther || got.location != "/login" {
			t.Fatalf("GET /setup after owner = HTTP %d", got.status)
		}
		var owners int
		if err := f.db.QueryRow("SELECT count(*) FROM hub_auth_members").Scan(&owners); err != nil || owners != 1 {
			t.Fatalf("member rows = %d, %v", owners, err)
		}
	})
	t.Run("checks Origin", func(t *testing.T) {
		f := newPasswordHub(t)
		for _, origin := range []string{"", "https://evil.example"} {
			if got := f.do(f.browser(), http.MethodPost, "/setup", setupForm(f.setupCode), origin); got.status != http.StatusForbidden {
				t.Fatalf("setup with Origin %q = HTTP %d", origin, got.status)
			}
		}
	})
}

func TestPasswordLogin(t *testing.T) {
	f := newPasswordHub(t)
	owner := f.setupOwner()
	member := f.join(f.createLink(owner, "/access/members/invite"), "alice", "alice password 1")
	_ = member
	login := func(username, password string) pageResult {
		return f.post(f.browser(), "/login", url.Values{"username": {username}, "password": {password}})
	}

	t.Run("success sets a session cookie", func(t *testing.T) {
		client := f.login("Alice", "alice password 1")
		if got := f.get(client, "/access/sessions"); got.status != http.StatusOK {
			t.Fatalf("signed-in page = HTTP %d", got.status)
		}
		if got := f.get(client, "/login"); got.status != http.StatusSeeOther || got.location != "/" {
			t.Fatalf("GET /login when signed in = HTTP %d to %q", got.status, got.location)
		}
	})
	t.Run("wrong password and unknown user give the same answer", func(t *testing.T) {
		wrong, unknown := login("alice", "not the password"), login("nobody", "not the password")
		if wrong.status != http.StatusUnauthorized || unknown.status != http.StatusUnauthorized {
			t.Fatalf("statuses = %d, %d", wrong.status, unknown.status)
		}
		if !strings.Contains(wrong.body, msgWrongPassword) || strings.ReplaceAll(wrong.body, "alice", "") != strings.ReplaceAll(unknown.body, "nobody", "") {
			t.Fatal("wrong password and unknown username responses differ")
		}
		if strings.Contains(wrong.body, "not the password") {
			t.Fatal("the page echoed the password")
		}
		f.h.accounts.password.limiter.succeed("alice")
	})
	t.Run("locks a username after five failures", func(t *testing.T) {
		for range signInFailureLimit {
			login("alice", "not the password")
		}
		if got := login("alice", "alice password 1"); got.status != http.StatusTooManyRequests || !strings.Contains(got.body, msgTooManyTries) {
			t.Fatalf("login during lockout = HTTP %d", got.status)
		}
		f.login("owner", ownerPassword)
		f.h.accounts.password.limiter.succeed("alice")
	})
	t.Run("continues to terminal approval", func(t *testing.T) {
		client := f.browser()
		if got := f.get(client, "/auth/device"); got.location != "/login?device=1" {
			t.Fatalf("device approval without session redirected to %q", got.location)
		}
		if got := f.get(client, "/login?device=1"); !strings.Contains(got.body, `name="device" value="1"`) {
			t.Fatal("login form dropped device=1")
		}
		got := f.post(client, "/login", url.Values{"username": {"alice"}, "password": {"alice password 1"}, "device": {"1"}})
		if got.status != http.StatusSeeOther || got.location != "/auth/device" {
			t.Fatalf("login with device=1 = HTTP %d to %q", got.status, got.location)
		}
		if got := f.get(client, "/auth/device"); got.status != http.StatusOK || !strings.Contains(got.body, "alice") {
			t.Fatalf("device approval after sign-in = HTTP %d", got.status)
		}
	})
	t.Run("checks Origin", func(t *testing.T) {
		form := url.Values{"username": {"alice"}, "password": {"alice password 1"}}
		if got := f.do(f.browser(), http.MethodPost, "/login", form, ""); got.status != http.StatusForbidden {
			t.Fatalf("login without Origin = HTTP %d", got.status)
		}
	})
	t.Run("refuses a removed member", func(t *testing.T) {
		if got := f.post(owner, "/access/members/"+f.memberID("alice")+"/revoke", url.Values{}); got.status != http.StatusSeeOther {
			t.Fatalf("remove member = HTTP %d", got.status)
		}
		if got := login("alice", "alice password 1"); got.status != http.StatusForbidden || !strings.Contains(got.body, msgMemberRemoved) {
			t.Fatalf("removed member login = HTTP %d", got.status)
		}
		if got := f.get(member, "/access/sessions"); got.status != http.StatusSeeOther {
			t.Fatalf("removed member's browser session still works: HTTP %d", got.status)
		}
	})
	t.Run("sign out revokes the browser session", func(t *testing.T) {
		client := f.login("owner", ownerPassword)
		if got := f.post(client, "/logout", url.Values{}); got.status != http.StatusOK {
			t.Fatalf("logout = HTTP %d", got.status)
		}
		if got := f.get(client, "/"); got.status != http.StatusSeeOther {
			t.Fatalf("dashboard after sign out = HTTP %d", got.status)
		}
	})
}
