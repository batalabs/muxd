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

// enrollTestWorker pairs a worker directly in the store and returns its ID.
func enrollTestWorker(t *testing.T, f *passwordHub) string {
	t.Helper()
	ctx := context.Background()
	invite, err := issueWorkerInvitation(ctx, f.db, "https://worker.example", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	device, _, err := enrollWorker(ctx, f.db, invite.secret, "Test worker", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return device.workerID
}

func grantCount(t *testing.T, f *passwordHub, memberID string) int {
	t.Helper()
	var n int
	if err := f.db.QueryRow("SELECT count(*) FROM hub_auth_worker_grants WHERE member_id=?", memberID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestPasswordInvites(t *testing.T) {
	f := newPasswordHub(t)
	f.h.plainPages = true // this test reads the server-rendered page
	owner := f.setupOwner()

	t.Run("join once, then the link is spent", func(t *testing.T) {
		link := f.createLink(owner, "/access/members/invite")
		if page := f.get(owner, "/access/members"); strings.Contains(page.body, link) || !strings.Contains(page.body, "Unused invite link") {
			t.Fatal("members page showed the invite secret again or omitted the pending invite")
		}
		if got := f.get(f.browser(), link); got.status != http.StatusOK || !strings.Contains(got.body, `name="username"`) {
			t.Fatalf("GET invite = HTTP %d", got.status)
		}
		if got := f.do(f.browser(), http.MethodPost, link, url.Values{"username": {"alice"}}, ""); got.status != http.StatusForbidden {
			t.Fatalf("join without Origin = HTTP %d", got.status)
		}
		taken := url.Values{"username": {"OWNER"}, "password": {"alice password 1"}, "confirm": {"alice password 1"}}
		if got := f.post(f.browser(), link, taken); got.status != http.StatusConflict {
			t.Fatalf("join with a taken username = HTTP %d", got.status)
		}
		alice := f.join(link, "Alice", "alice password 1")
		if got := f.get(alice, "/access/sessions"); got.status != http.StatusOK {
			t.Fatalf("joined member page = HTTP %d", got.status)
		}
		var role string
		if err := f.db.QueryRow("SELECT role FROM hub_auth_members WHERE issuer=? AND subject='alice'", passwordIssuer).Scan(&role); err != nil || role != "member" {
			t.Fatalf("joined role = %q, %v", role, err)
		}
		reuse := url.Values{"username": {"mallory"}, "password": {"mallory password"}, "confirm": {"mallory password"}}
		if got := f.post(f.browser(), link, reuse); got.status != http.StatusGone || !strings.Contains(got.body, msgLinkInvalid) {
			t.Fatalf("reused invite = HTTP %d", got.status)
		}
	})
	t.Run("expired links are refused", func(t *testing.T) {
		link := f.createLink(owner, "/access/members/invite")
		if _, err := f.db.Exec("UPDATE hub_auth_member_invites SET expires_at = ? WHERE used_at IS NULL AND kind='invite'", time.Now().Add(-time.Minute).UnixMilli()); err != nil {
			t.Fatal(err)
		}
		if got := f.get(f.browser(), link); got.status != http.StatusGone || !strings.Contains(got.body, msgLinkInvalid) {
			t.Fatalf("expired invite = HTTP %d", got.status)
		}
	})
	t.Run("revoked links are refused", func(t *testing.T) {
		link := f.createLink(owner, "/access/members/invite")
		var id string
		if err := f.db.QueryRow("SELECT id FROM hub_auth_member_invites WHERE used_at IS NULL AND revoked_at IS NULL AND expires_at > ?", time.Now().UnixMilli()).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if got := f.post(owner, "/access/members/invites/"+id+"/revoke", url.Values{}); got.status != http.StatusSeeOther {
			t.Fatalf("revoke invite = HTTP %d", got.status)
		}
		form := url.Values{"username": {"carol"}, "password": {"carol password"}, "confirm": {"carol password"}}
		if got := f.post(f.browser(), link, form); got.status != http.StatusGone {
			t.Fatalf("revoked invite = HTTP %d", got.status)
		}
	})
	t.Run("members cannot create invites", func(t *testing.T) {
		alice := f.login("alice", "alice password 1")
		if got := f.post(alice, "/access/members/invite", url.Values{}); got.status != http.StatusForbidden {
			t.Fatalf("member invite = HTTP %d", got.status)
		}
	})
	t.Run("joined members have no workers until granted by username", func(t *testing.T) {
		worker := enrollTestWorker(t, f)
		alice := f.memberID("alice")
		if grantCount(t, f, alice) != 0 {
			t.Fatal("a new member started with worker grants")
		}
		if page := f.get(owner, "/access/workers"); !strings.Contains(page.body, `aria-label="Username"`) {
			t.Fatal("worker access does not ask for a username")
		}
		if got := f.post(owner, "/access/workers/"+worker+"/grant", url.Values{"subject": {"ALICE"}}); got.status != http.StatusSeeOther {
			t.Fatalf("grant by username = HTTP %d: %s", got.status, got.body)
		}
		if grantCount(t, f, alice) != 1 {
			t.Fatal("grant by username was not stored")
		}
		if got := f.post(owner, "/access/workers/"+worker+"/grant", url.Values{"subject": {"stranger"}}); got.status != http.StatusConflict {
			t.Fatalf("grant to unknown username = HTTP %d", got.status)
		}
		var members int
		if err := f.db.QueryRow("SELECT count(*) FROM hub_auth_members WHERE subject='stranger'").Scan(&members); err != nil || members != 0 {
			t.Fatal("granting an unknown username created a member")
		}
	})
}

func TestPasswordResetAndChange(t *testing.T) {
	f := newPasswordHub(t)
	f.h.plainPages = true // this test reads the server-rendered page
	owner := f.setupOwner()
	f.join(f.createLink(owner, "/access/members/invite"), "alice", "alice password 1")
	if _, _, err := issueMemberDevice(context.Background(), f.db, f.memberID("alice"), cliDevice, "Terminal", time.Now()); err != nil {
		t.Fatal(err)
	}

	t.Run("reset revokes every device and pending terminal approval", func(t *testing.T) {
		other := f.login("alice", "alice password 1")
		link := f.createLink(owner, "/access/members/"+f.memberID("alice")+"/reset")
		if !strings.HasPrefix(link, "/reset/") {
			t.Fatalf("reset link %q", link)
		}
		if got := f.get(f.browser(), link); got.status != http.StatusOK {
			t.Fatalf("GET reset = HTTP %d", got.status)
		}
		short := url.Values{"password": {"short"}, "confirm": {"short"}}
		if got := f.post(f.browser(), link, short); got.status != http.StatusBadRequest {
			t.Fatalf("short reset password = HTTP %d", got.status)
		}
		form := url.Values{"password": {"alice password 2"}, "confirm": {"alice password 2"}}
		got := f.post(f.browser(), link, form)
		if got.status != http.StatusOK || !strings.Contains(got.body, "Password changed. Sign in again.") {
			t.Fatalf("reset = HTTP %d", got.status)
		}
		if n := f.activeDevices("alice"); n != 0 {
			t.Fatalf("%d devices survived the reset", n)
		}
		if got := f.get(other, "/access/sessions"); got.status != http.StatusSeeOther {
			t.Fatal("a browser session survived the reset")
		}
		if got := f.post(f.browser(), "/login", url.Values{"username": {"alice"}, "password": {"alice password 1"}}); got.status != http.StatusUnauthorized {
			t.Fatal("the old password still works")
		}
		f.login("alice", "alice password 2")
		if got := f.post(f.browser(), link, form); got.status != http.StatusGone {
			t.Fatalf("reused reset link = HTTP %d", got.status)
		}
		if f.activeDevices("owner") == 0 {
			t.Fatal("resetting a member signed the owner out")
		}
	})
	t.Run("change keeps only the current browser", func(t *testing.T) {
		current, other := f.login("alice", "alice password 2"), f.login("alice", "alice password 2")
		if _, _, err := issueMemberDevice(context.Background(), f.db, f.memberID("alice"), cliDevice, "Terminal", time.Now()); err != nil {
			t.Fatal(err)
		}
		if got := f.get(current, "/access/password"); got.status != http.StatusOK || !strings.Contains(got.body, `name="current"`) {
			t.Fatalf("GET change password = HTTP %d", got.status)
		}
		wrong := url.Values{"current": {"not my password"}, "password": {"alice password 3"}, "confirm": {"alice password 3"}}
		if got := f.post(current, "/access/password", wrong); got.status != http.StatusUnauthorized {
			t.Fatalf("change with wrong current password = HTTP %d", got.status)
		}
		form := url.Values{"current": {"alice password 2"}, "password": {"alice password 3"}, "confirm": {"alice password 3"}}
		if got := f.do(current, http.MethodPost, "/access/password", form, "https://evil.example"); got.status != http.StatusForbidden {
			t.Fatalf("cross-origin change = HTTP %d", got.status)
		}
		if got := f.post(current, "/access/password", form); got.status != http.StatusOK || !strings.Contains(got.body, "Password changed") {
			t.Fatalf("change password = HTTP %d", got.status)
		}
		if n := f.activeDevices("alice"); n != 1 {
			t.Fatalf("%d devices remain, want only the current browser", n)
		}
		if got := f.get(current, "/access/sessions"); got.status != http.StatusOK {
			t.Fatal("the current browser was signed out")
		}
		if got := f.get(other, "/access/sessions"); got.status != http.StatusSeeOther {
			t.Fatal("another browser survived the password change")
		}
		f.login("alice", "alice password 3")
	})
}
