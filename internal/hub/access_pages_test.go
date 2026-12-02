// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

// getJSON loads a page's data the way the React page refreshes it.
func (f *passwordHub) getJSON(client *http.Client, path string) (int, string) {
	f.t.Helper()
	req, err := http.NewRequest(http.MethodGet, f.origin+path, nil)
	if err != nil {
		f.t.Fatal(err)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode == http.StatusOK && resp.Header.Get("Cache-Control") != "no-store" {
		f.t.Fatalf("GET %s page data may be cached", path)
	}
	return resp.StatusCode, string(raw)
}

// decodeJSON fails the test unless body is JSON for v.
func decodeJSON(t *testing.T, body string, v any) {
	t.Helper()
	if err := json.Unmarshal([]byte(body), v); err != nil {
		t.Fatalf("not JSON (%v): %s", err, body)
	}
}

// wantJSONError checks a refused action answers {"Error": message} with status.
func wantJSONError(t *testing.T, status int, body string, wantStatus int, wantText string) {
	t.Helper()
	var failure struct{ Error string }
	if status != wantStatus || json.Unmarshal([]byte(body), &failure) != nil || !strings.Contains(failure.Error, wantText) {
		t.Fatalf("HTTP %d %s; want %d with an Error containing %q", status, body, wantStatus, wantText)
	}
}

func TestWorkerAccessPageJSON(t *testing.T) {
	f := newPasswordHub(t)
	owner := f.setupOwner()
	f.join(f.createLink(owner, "/access/members/invite"), "alice", "alice password 1")
	invite, err := issueWorkerInvitation(context.Background(), f.db, "https://worker.example", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	device, credential, err := enrollWorker(context.Background(), f.db, invite.secret, "Test worker", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	worker := device.workerID

	var paired workerAccessView
	t.Run("pairing returns the code once with the page data", func(t *testing.T) {
		status, body := f.postJSON(owner, "/access/workers/invite", url.Values{"endpoint": {"https://build.example:4096"}})
		if status != http.StatusOK {
			t.Fatalf("HTTP %d: %s", status, body)
		}
		decodeJSON(t, body, &paired)
		if paired.Page != "worker_access" || paired.Pairing == nil || paired.Pairing.Code == "" || paired.Pairing.Hub != f.origin {
			t.Fatalf("view = %+v", paired)
		}
		_, page := f.getJSON(owner, "/access/workers")
		if strings.Contains(page, paired.Pairing.Code) || strings.Contains(page, `"Pairing"`) {
			t.Fatal("the page data shows the pairing code again")
		}
	})
	t.Run("the page data lists the worker without its credential", func(t *testing.T) {
		status, body := f.getJSON(owner, "/access/workers")
		var view workerAccessView
		decodeJSON(t, body, &view)
		if status != http.StatusOK || len(view.Workers) != 1 || view.Workers[0].ID != worker || !view.PasswordMode {
			t.Fatalf("HTTP %d view = %+v", status, view)
		}
		if strings.Contains(body, credential) {
			t.Fatal("the page data contains the worker credential")
		}
	})
	t.Run("revoking the unused code answers the page data", func(t *testing.T) {
		status, body := f.postJSON(owner, "/access/workers/invites/"+paired.Pairing.InviteID+"/revoke", url.Values{})
		var view workerAccessView
		decodeJSON(t, body, &view)
		if status != http.StatusOK || view.Notice == "" || view.Pairing != nil {
			t.Fatalf("HTTP %d: %s", status, body)
		}
	})
	t.Run("grant and remove access", func(t *testing.T) {
		status, body := f.postJSON(owner, "/access/workers/"+worker+"/grant", url.Values{"subject": {"Alice"}})
		var view workerAccessView
		decodeJSON(t, body, &view)
		if status != http.StatusOK || len(view.Workers[0].Grants) != 1 || view.Workers[0].Grants[0].Subject != "alice" {
			t.Fatalf("HTTP %d: %s", status, body)
		}
		status, body = f.postJSON(owner, "/access/workers/"+worker+"/grants/"+f.memberID("alice")+"/revoke", url.Values{})
		view = workerAccessView{}
		decodeJSON(t, body, &view)
		if status != http.StatusOK || len(view.Workers[0].Grants) != 0 {
			t.Fatalf("HTTP %d: %s", status, body)
		}
	})
	t.Run("refusals come back as messages", func(t *testing.T) {
		status, body := f.postJSON(owner, "/access/workers/invite", url.Values{"endpoint": {"http://plain.example"}})
		wantJSONError(t, status, body, http.StatusBadRequest, "HTTPS origin")
		status, body = f.postJSON(owner, "/access/workers/"+worker+"/grant", url.Values{"subject": {"owner"}})
		wantJSONError(t, status, body, http.StatusConflict, "already see every worker")
		status, body = f.postJSON(owner, "/access/workers/"+worker+"/grant", url.Values{"subject": {"stranger"}})
		wantJSONError(t, status, body, http.StatusConflict, "Invite them from Members")
		status, body = f.postJSON(owner, "/access/workers/no-such-worker/grant", url.Values{"subject": {"alice"}})
		wantJSONError(t, status, body, http.StatusNotFound, "no longer paired")
	})
	t.Run("revoking the worker answers the page data without it", func(t *testing.T) {
		status, body := f.postJSON(owner, "/access/workers/"+worker+"/revoke", url.Values{})
		var view workerAccessView
		decodeJSON(t, body, &view)
		if status != http.StatusOK || len(view.Workers) != 0 || view.Notice == "" {
			t.Fatalf("HTTP %d: %s", status, body)
		}
	})
}

func TestMembersPageJSON(t *testing.T) {
	f := newPasswordHub(t)
	owner := f.setupOwner()
	alice := f.join(f.createLink(owner, "/access/members/invite"), "alice", "alice password 1")

	t.Run("an invite link comes back once", func(t *testing.T) {
		status, body := f.postJSON(owner, "/access/members/invite", url.Values{})
		var view membersView
		decodeJSON(t, body, &view)
		if status != http.StatusOK || view.Created == nil || !strings.HasPrefix(view.Created.URL, f.origin+"/join/") ||
			view.Created.Username != "" || len(view.Invites) != 1 {
			t.Fatalf("HTTP %d: %s", status, body)
		}
		secret := strings.TrimPrefix(view.Created.URL, f.origin+"/join/")
		_, page := f.getJSON(owner, "/access/members")
		if strings.Contains(page, secret) || strings.Contains(page, `"Created"`) {
			t.Fatal("the page data shows the invite link again")
		}
		status, body = f.postJSON(owner, "/access/members/invites/"+view.Invites[0].ID+"/revoke", url.Values{})
		view = membersView{}
		decodeJSON(t, body, &view)
		if status != http.StatusOK || len(view.Invites) != 0 || view.Notice == "" || view.Created != nil {
			t.Fatalf("HTTP %d: %s", status, body)
		}
	})
	t.Run("a reset link names the member", func(t *testing.T) {
		status, body := f.postJSON(owner, "/access/members/"+f.memberID("alice")+"/reset", url.Values{})
		var view membersView
		decodeJSON(t, body, &view)
		if status != http.StatusOK || view.Created == nil || view.Created.Username != "alice" ||
			!strings.HasPrefix(view.Created.URL, f.origin+"/reset/") {
			t.Fatalf("HTTP %d: %s", status, body)
		}
	})
	t.Run("role changes answer the page data with the viewer's actions", func(t *testing.T) {
		status, body := f.postJSON(owner, "/access/members/"+f.memberID("alice")+"/admin", url.Values{})
		var view membersView
		decodeJSON(t, body, &view)
		if status != http.StatusOK || view.Notice == "" {
			t.Fatalf("HTTP %d: %s", status, body)
		}
		for _, row := range view.Members {
			if row.Username == "alice" && (row.Role != roleAdmin || !row.CanDemote || row.CanPromote) {
				t.Fatalf("alice row = %+v", row)
			}
			if row.Username == "owner" && (row.CanManage || row.CanDemote) {
				t.Fatalf("owner row offers actions: %+v", row)
			}
		}
		status, body = f.postJSON(owner, "/access/members/"+f.memberID("alice")+"/member", url.Values{})
		if status != http.StatusOK {
			t.Fatalf("demote = HTTP %d: %s", status, body)
		}
	})
	t.Run("remove and readmit", func(t *testing.T) {
		id := f.memberID("alice")
		if status, body := f.postJSON(owner, "/access/members/"+id+"/revoke", url.Values{}); status != http.StatusOK {
			t.Fatalf("remove = HTTP %d: %s", status, body)
		}
		status, body := f.postJSON(owner, "/access/members/"+id+"/revoke", url.Values{})
		wantJSONError(t, status, body, http.StatusNotFound, "already removed")
		status, body = f.postJSON(owner, "/access/members/"+id+"/restore", url.Values{})
		var view membersView
		decodeJSON(t, body, &view)
		if status != http.StatusOK || view.Notice == "" {
			t.Fatalf("readmit = HTTP %d: %s", status, body)
		}
	})
	t.Run("refusals come back as messages", func(t *testing.T) {
		status, body := f.postJSON(owner, "/access/members/"+f.memberID("owner")+"/revoke", url.Values{})
		wantJSONError(t, status, body, http.StatusForbidden, "owner cannot be removed")
		status, body = f.postJSON(owner, "/access/members/no-such-member/admin", url.Values{})
		wantJSONError(t, status, body, http.StatusNotFound, "not on this Hub")
		status, body = f.postJSON(owner, "/access/members/"+f.memberID("alice")+"/member", url.Values{})
		wantJSONError(t, status, body, http.StatusConflict, "already a member")
		alice = f.login("alice", "alice password 1")
		status, body = f.postJSON(alice, "/access/members/invite", url.Values{})
		wantJSONError(t, status, body, http.StatusForbidden, "owner or admin")
		status, body = f.getJSON(alice, "/access/members")
		wantJSONError(t, status, body, http.StatusForbidden, "owner or admin")
	})
}

func TestAccessPagesRenderInTheDashboardShell(t *testing.T) {
	_, bundleErr := fs.Stat(staticFS, "static/react/app.js")
	bundled := bundleErr == nil
	f := newPasswordHub(t)
	owner := f.setupOwner()
	member := f.join(f.createLink(owner, "/access/members/invite"), "alice", "alice password 1")
	for _, tt := range []struct {
		path       string
		browser    *http.Client
		memberMode bool
	}{
		{"/access/workers", owner, false},
		{"/access/members", owner, false},
		{"/access/devices", owner, false},
		{"/access/password", owner, false},
		{"/access/devices", member, true},
		{"/access/password", member, true},
	} {
		got := f.get(tt.browser, tt.path)
		if got.status != http.StatusOK {
			t.Fatalf("GET %s = HTTP %d", tt.path, got.status)
		}
		if shell := strings.Contains(got.body, `id="hub-react"`); shell != bundled {
			t.Fatalf("GET %s in the React shell = %v, bundle embedded = %v", tt.path, shell, bundled)
		}
		if bundled && strings.Contains(got.body, `data-member-mode="true"`) != tt.memberMode {
			t.Fatalf("GET %s member mode = %v, want %v", tt.path, !tt.memberMode, tt.memberMode)
		}
	}
	f.h.plainPages = true
	if got := f.get(owner, "/access/members"); strings.Contains(got.body, `id="hub-react"`) || !strings.Contains(got.body, "Create invite link") {
		t.Fatal("the server-rendered Members page is not served without the React page")
	}
}
