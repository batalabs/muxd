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

// roleHub is a password Hub with an owner, two admins and two members, each
// signed in to its own browser, plus one paired worker.
type roleHub struct {
	*passwordHub
	browsers map[string]*http.Client // owner, admin, admin2, member, member2
	ids      map[string]string
	workerID string
}

func newRoleHub(t *testing.T) *roleHub {
	t.Helper()
	f := &roleHub{passwordHub: newPasswordHub(t), browsers: map[string]*http.Client{}, ids: map[string]string{}}
	f.browsers["owner"] = f.setupOwner()
	f.ids["owner"] = f.memberID("owner")
	for _, name := range []string{"admin", "admin2", "member", "member2"} {
		link := f.createLink(f.browsers["owner"], "/access/members/invite")
		f.browsers[name] = f.join(link, name, name+" password 1")
		f.ids[name] = f.memberID(name)
	}
	for _, name := range []string{"admin", "admin2"} {
		if _, err := f.db.Exec("UPDATE hub_auth_members SET role='admin' WHERE id=?", f.ids[name]); err != nil {
			t.Fatal(err)
		}
	}
	f.workerID = enrollTestWorker(t, f.passwordHub)
	return f
}

func (f *roleHub) role(name string) (role string, removed bool) {
	f.t.Helper()
	if err := f.db.QueryRow("SELECT role, revoked_at IS NOT NULL FROM hub_auth_members WHERE id=?", f.ids[name]).Scan(&role, &removed); err != nil {
		f.t.Fatal(err)
	}
	return role, removed
}

// roleOutcome is the expected status for the owner, an admin and a member.
type roleOutcome struct{ owner, admin, member int }

func (o roleOutcome) of(actor string) int {
	switch actor {
	case "owner":
		return o.owner
	case "admin":
		return o.admin
	}
	return o.member
}

var actors = []string{"owner", "admin", "member"}

func TestRoleMatrixPages(t *testing.T) {
	f := newRoleHub(t)
	allowed := roleOutcome{http.StatusOK, http.StatusOK, http.StatusForbidden}
	for _, path := range []string{"/access/members", "/access/workers", "/access/models", "/sessions", "/nodes",
		"/workers", "/logs", "/memory", "/settings"} {
		for _, actor := range actors {
			t.Run(actor+" GET "+path, func(t *testing.T) {
				got := f.get(f.browsers[actor], path)
				if got.status != allowed.of(actor) {
					t.Fatalf("GET %s as %s = HTTP %d, want %d: %s", path, actor, got.status, allowed.of(actor), got.body)
				}
				if got.status == http.StatusForbidden && !strings.Contains(got.body, "owner or admin") {
					t.Fatalf("403 without a clear message: %q", got.body)
				}
			})
		}
	}
	t.Run("the home page and nav match the role", func(t *testing.T) {
		for _, tt := range []struct {
			actor      string
			memberMode bool
		}{{"owner", false}, {"admin", false}, {"member", true}} {
			for _, path := range []string{"/", "/access/sessions"} {
				got := f.get(f.browsers[tt.actor], path)
				if got.status != http.StatusOK || strings.Contains(got.body, `data-member-mode="true"`) != tt.memberMode {
					t.Fatalf("GET %s as %s = HTTP %d, member mode %v; want %v", path, tt.actor, got.status,
						strings.Contains(got.body, `data-member-mode="true"`), tt.memberMode)
				}
			}
		}
	})
}

// roleAction is a state-changing route. prepare runs before the request on a
// fresh Hub; path may name the target as {owner}, {admin2}, {member2} or {worker}.
type roleAction struct {
	name    string
	path    string
	form    url.Values
	prepare func(*roleHub)
	want    roleOutcome
}

func (f *roleHub) expand(path string) string {
	for name, id := range f.ids {
		path = strings.ReplaceAll(path, "{"+name+"}", id)
	}
	return strings.ReplaceAll(path, "{worker}", f.workerID)
}

func removeFirst(name string) func(*roleHub) {
	return func(f *roleHub) {
		if err := removeHubMember(context.Background(), f.db, f.ids[name], time.Now()); err != nil {
			f.t.Fatal(err)
		}
	}
}

func TestRoleMatrixActions(t *testing.T) {
	const seeOther, ok, forbidden = http.StatusSeeOther, http.StatusOK, http.StatusForbidden
	tests := []roleAction{
		{name: "invite", path: "/access/members/invite", want: roleOutcome{ok, ok, forbidden}},
		{name: "remove a member", path: "/access/members/{member2}/revoke", want: roleOutcome{seeOther, seeOther, forbidden}},
		{name: "remove an admin", path: "/access/members/{admin2}/revoke", want: roleOutcome{seeOther, forbidden, forbidden}},
		{name: "remove the owner", path: "/access/members/{owner}/revoke", want: roleOutcome{forbidden, forbidden, forbidden}},
		{name: "readmit a member", path: "/access/members/{member2}/restore", prepare: removeFirst("member2"),
			want: roleOutcome{seeOther, seeOther, forbidden}},
		{name: "readmit an admin", path: "/access/members/{admin2}/restore", prepare: removeFirst("admin2"),
			want: roleOutcome{seeOther, forbidden, forbidden}},
		{name: "reset a member", path: "/access/members/{member2}/reset", want: roleOutcome{ok, ok, forbidden}},
		{name: "reset an admin", path: "/access/members/{admin2}/reset", want: roleOutcome{ok, forbidden, forbidden}},
		{name: "reset the owner", path: "/access/members/{owner}/reset", want: roleOutcome{forbidden, forbidden, forbidden}},
		{name: "promote a member", path: "/access/members/{member2}/admin", want: roleOutcome{seeOther, forbidden, forbidden}},
		{name: "demote an admin", path: "/access/members/{admin2}/member", want: roleOutcome{seeOther, forbidden, forbidden}},
		{name: "demote the owner", path: "/access/members/{owner}/member", want: roleOutcome{forbidden, forbidden, forbidden}},
		{name: "promote the owner", path: "/access/members/{owner}/admin", want: roleOutcome{forbidden, forbidden, forbidden}},
		{name: "grant a worker", path: "/access/workers/{worker}/grant", form: url.Values{"subject": {"member2"}},
			want: roleOutcome{seeOther, seeOther, forbidden}},
		{name: "revoke a worker grant", path: "/access/workers/{worker}/grants/{member2}/revoke",
			want: roleOutcome{seeOther, seeOther, forbidden}},
		{name: "pair a worker", path: "/access/workers/invite", form: url.Values{"endpoint": {"https://worker.example"}},
			want: roleOutcome{ok, ok, forbidden}},
		{name: "revoke a worker", path: "/access/workers/{worker}/revoke", want: roleOutcome{seeOther, seeOther, forbidden}},
		// An invalid hosted model form shows the request passed the role check.
		{name: "add a hosted model", path: "/access/models", form: url.Values{"label": {""}},
			want: roleOutcome{http.StatusBadRequest, http.StatusBadRequest, forbidden}},
	}
	for _, tt := range tests {
		for _, actor := range actors {
			t.Run(actor+" "+tt.name, func(t *testing.T) {
				f := newRoleHub(t)
				if tt.prepare != nil {
					tt.prepare(f)
				}
				form := tt.form
				if form == nil {
					form = url.Values{}
				}
				got := f.post(f.browsers[actor], f.expand(tt.path), form)
				if got.status != tt.want.of(actor) {
					t.Fatalf("POST %s as %s = HTTP %d, want %d: %s", tt.path, actor, got.status, tt.want.of(actor), got.body)
				}
				if got.status == forbidden && strings.TrimSpace(got.body) == "" {
					t.Fatal("403 without a message")
				}
			})
		}
	}
}

func TestRoleChangesPersistAndApply(t *testing.T) {
	f := newRoleHub(t)
	owner, member2 := f.browsers["owner"], f.browsers["member2"]
	if got := f.get(member2, "/access/members"); got.status != http.StatusForbidden {
		t.Fatalf("member opened Members: HTTP %d", got.status)
	}
	if got := f.post(owner, "/access/members/"+f.ids["member2"]+"/admin", url.Values{}); got.status != http.StatusSeeOther {
		t.Fatalf("promote = HTTP %d: %s", got.status, got.body)
	}
	if role, _ := f.role("member2"); role != roleAdmin {
		t.Fatalf("role after promotion = %q", role)
	}
	// The role is read on every request, so the open browser gains access.
	if got := f.get(member2, "/access/members"); got.status != http.StatusOK {
		t.Fatalf("promoted admin opened Members: HTTP %d", got.status)
	}
	if got := f.post(owner, "/access/members/"+f.ids["member2"]+"/admin", url.Values{}); got.status != http.StatusConflict {
		t.Fatalf("promoting an admin again = HTTP %d", got.status)
	}
	if got := f.post(owner, "/access/members/"+f.ids["member2"]+"/member", url.Values{}); got.status != http.StatusSeeOther {
		t.Fatalf("demote = HTTP %d: %s", got.status, got.body)
	}
	if role, _ := f.role("member2"); role != roleMember {
		t.Fatalf("role after demotion = %q", role)
	}
	if got := f.get(member2, "/access/members"); got.status != http.StatusForbidden {
		t.Fatalf("demoted member opened Members: HTTP %d", got.status)
	}
	t.Run("a removed member cannot be promoted", func(t *testing.T) {
		removeFirst("member")(f)
		if got := f.post(owner, "/access/members/"+f.ids["member"]+"/admin", url.Values{}); got.status != http.StatusConflict {
			t.Fatalf("promote removed = HTTP %d", got.status)
		}
	})
	t.Run("a readmitted admin keeps the admin role", func(t *testing.T) {
		removeFirst("admin2")(f)
		if got := f.post(owner, "/access/members/"+f.ids["admin2"]+"/restore", url.Values{}); got.status != http.StatusSeeOther {
			t.Fatalf("readmit = HTTP %d", got.status)
		}
		if role, removed := f.role("admin2"); role != roleAdmin || removed {
			t.Fatalf("readmitted admin2 = %q removed=%v", role, removed)
		}
	})
	t.Run("an unknown member is not found", func(t *testing.T) {
		if got := f.post(owner, "/access/members/no-such-id/admin", url.Values{}); got.status != http.StatusNotFound {
			t.Fatalf("promote unknown = HTTP %d", got.status)
		}
	})
	t.Run("the owner cannot change their own role", func(t *testing.T) {
		got := f.post(owner, "/access/members/"+f.ids["owner"]+"/member", url.Values{})
		if got.status != http.StatusForbidden || !strings.Contains(got.body, "owner") {
			t.Fatalf("owner self-demotion = HTTP %d: %s", got.status, got.body)
		}
		if role, removed := f.role("owner"); role != roleOwner || removed {
			t.Fatalf("owner = %q removed=%v", role, removed)
		}
	})
	t.Run("an admin cannot remove or reset another admin", func(t *testing.T) {
		got := f.post(f.browsers["admin"], "/access/members/"+f.ids["admin2"]+"/revoke", url.Values{})
		if got.status != http.StatusForbidden || !strings.Contains(got.body, "Only the Hub owner") {
			t.Fatalf("admin removing admin = HTTP %d: %s", got.status, got.body)
		}
		if _, removed := f.role("admin2"); removed {
			t.Fatal("admin2 was removed")
		}
	})
	t.Run("granting an admin a worker explains why", func(t *testing.T) {
		got := f.post(owner, "/access/workers/"+f.workerID+"/grant", url.Values{"subject": {"admin"}})
		if got.status != http.StatusConflict || !strings.Contains(got.body, "every worker") {
			t.Fatalf("grant to admin = HTTP %d: %s", got.status, got.body)
		}
	})
}

// memberRow returns the Members page list item for username.
func memberRow(t *testing.T, body, username string) string {
	t.Helper()
	start := strings.Index(body, `<li data-member="`+username+`">`)
	if start < 0 {
		t.Fatalf("Members page has no row for %s", username)
	}
	end := strings.Index(body[start:], "</li>")
	return body[start : start+end]
}

func TestMembersPageShowsRolesAndAllowedActions(t *testing.T) {
	f := newRoleHub(t)
	f.h.plainPages = true // this test reads the server-rendered page
	removeFirst("member2")(f)
	type row struct {
		user, badge string
		has, lacks  []string
	}
	tests := []struct {
		viewer string
		rows   []row
	}{
		{"owner", []row{
			{"owner", "Owner", nil, []string{"Remove", "Reset password", "Make admin", "Remove admin", "Readmit"}},
			{"admin", "Admin", []string{"Remove admin", "Reset password", "Remove member", "<details"}, []string{"Make admin"}},
			{"member", "Member", []string{"Make admin", "Reset password", "Remove member"}, []string{"Remove admin"}},
			{"member2", "Member", []string{"Readmit member"}, []string{"Make admin", "Reset password"}},
		}},
		{"admin", []row{
			{"owner", "Owner", nil, []string{"Remove", "Reset password", "Make admin", "Readmit"}},
			{"admin2", "Admin", nil, []string{"Remove", "Reset password", "Make admin"}},
			{"member", "Member", []string{"Reset password", "Remove member"}, []string{"Make admin", "Remove admin"}},
			{"member2", "Member", []string{"Readmit member"}, []string{"Make admin"}},
		}},
	}
	for _, tt := range tests {
		page := f.get(f.browsers[tt.viewer], "/access/members")
		if page.status != http.StatusOK || !strings.Contains(page.body, "Create invite link") {
			t.Fatalf("Members as %s = HTTP %d", tt.viewer, page.status)
		}
		for _, r := range tt.rows {
			t.Run(tt.viewer+" sees "+r.user, func(t *testing.T) {
				html := memberRow(t, page.body, r.user)
				if !strings.Contains(html, `class="badge`) || !strings.Contains(html, ">"+r.badge+"</span>") {
					t.Fatalf("row lacks the %s badge: %s", r.badge, html)
				}
				for _, s := range r.has {
					if !strings.Contains(html, s) {
						t.Fatalf("row lacks %q: %s", s, html)
					}
				}
				for _, s := range r.lacks {
					if strings.Contains(html, s) {
						t.Fatalf("row has %q: %s", s, html)
					}
				}
			})
		}
	}
}
