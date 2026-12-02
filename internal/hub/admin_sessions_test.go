// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func adminSessionPath(node *Node, id, suffix string) string {
	return "/sessions/" + node.ID + "/" + id + suffix
}

func TestHubSessionsPage_ShowsMembers(t *testing.T) {
	f := newSessionsFixture(t)
	t.Run("is for the owner and admins only", func(t *testing.T) {
		if rec := f.get(t, "alice", "/sessions"); rec.Code != http.StatusForbidden {
			t.Fatalf("member GET /sessions = %d, want 403", rec.Code)
		}
	})
	var page adminSessionsPage
	rec := f.get(t, "owner", "/sessions")
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("status %d: %v", rec.Code, err)
	}
	if page.Page != "sessions" || len(page.Workers) != 2 {
		t.Fatalf("page = %+v", page)
	}
	members := map[string]string{}
	for _, row := range page.Sessions {
		members[row.ID] = row.Member
		if row.ID == aliceOffline {
			continue
		}
		if row.WorkerID != f.online.ID || !row.Stats {
			t.Fatalf("row = %+v, want the online worker's report", row)
		}
	}
	t.Run("lists an offline worker's recorded session without counts", func(t *testing.T) {
		var found *accountSessionRow
		for i := range page.Sessions {
			if page.Sessions[i].ID == aliceOffline {
				found = &page.Sessions[i]
			}
		}
		if found == nil {
			t.Fatal("the offline worker's session is not listed")
		}
		if found.WorkerID != f.offline.ID || found.WorkerOnline || found.Stats || found.WorkerName == "" || found.Member != "alice" || found.UpdatedAt.IsZero() {
			t.Fatalf("row = %+v", *found)
		}
	})
	tests := []struct{ id, want string }{
		{aliceOnline, "alice"},
		{aliceOffline, "alice"},
		{bobOnline, "bob"},
		{localSession, ""},
	}
	for _, tc := range tests {
		t.Run("attributes "+tc.id[:8]+" to "+tc.want, func(t *testing.T) {
			if got, ok := members[tc.id]; !ok || got != tc.want {
				t.Fatalf("member = %q (listed %v), want %q", got, ok, tc.want)
			}
		})
	}
	if strings.Contains(rec.Body.String(), "worker-fixture") {
		t.Fatal("page data carries the worker token")
	}
}

func TestAdminSessionDetail(t *testing.T) {
	f := newSessionsFixture(t)
	detail := func(t *testing.T, member, path string) (accountSessionDetail, int) {
		t.Helper()
		var d accountSessionDetail
		rec := f.get(t, member, path)
		if rec.Code == http.StatusOK {
			if err := json.Unmarshal(rec.Body.Bytes(), &d); err != nil {
				t.Fatal(err)
			}
		}
		return d, rec.Code
	}
	t.Run("members may not use the admin routes, even for their own session", func(t *testing.T) {
		for _, suffix := range []string{"", "/detail", "/messages", "/events"} {
			if rec := f.get(t, "alice", adminSessionPath(f.online, aliceOnline, suffix)); rec.Code != http.StatusForbidden {
				t.Fatalf("alice GET %s = %d, want 403", suffix, rec.Code)
			}
		}
	})
	t.Run("the owner reads a member's session with who started it", func(t *testing.T) {
		d, code := detail(t, "owner", adminSessionPath(f.online, aliceOnline, "/detail"))
		if code != http.StatusOK || d.Session.Member != "alice" || !d.Session.Stats || d.Session.InputTokens != 1200 || d.Session.Workspace != "/projects/alpha" {
			t.Fatalf("status %d, detail %+v", code, d.Session)
		}
	})
	t.Run("a session with no Hub record comes from the worker", func(t *testing.T) {
		d, code := detail(t, "owner", adminSessionPath(f.online, localSession, "/detail"))
		if code != http.StatusOK || d.Session.Member != "" || d.Session.Title != "Terminal work" || d.Session.Workspace != "/projects/alpha" {
			t.Fatalf("status %d, detail %+v", code, d.Session)
		}
	})
	t.Run("an offline worker's recorded session has details and no preview", func(t *testing.T) {
		d, code := detail(t, "owner", adminSessionPath(f.offline, aliceOffline, "/detail"))
		if code != http.StatusOK || d.Session.Member != "alice" || d.PreviewError != previewOffline || d.Session.WorkerOnline {
			t.Fatalf("status %d, detail %+v", code, d)
		}
	})
	t.Run("returns 404 for a session neither the Hub nor the worker knows", func(t *testing.T) {
		unknown := "e6666666-6666-4666-8666-666666666666"
		for _, p := range []string{
			adminSessionPath(f.online, unknown, "/detail"),
			adminSessionPath(f.offline, unknown, "/detail"),
			adminSessionPath(f.online, "not-a-session", "/detail"),
			"/sessions/unknown/" + aliceOnline + "/detail",
		} {
			if _, code := detail(t, "owner", p); code != http.StatusNotFound {
				t.Fatalf("GET %s = %d, want 404", p, code)
			}
		}
	})
	t.Run("serves the session page and conversation", func(t *testing.T) {
		var page sessionPageData
		rec := f.get(t, "owner", adminSessionPath(f.online, aliceOnline, ""))
		if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil || page.Page != "session" || !page.Admin || page.Session.Member != "alice" {
			t.Fatalf("status %d, page %+v, err %v", rec.Code, page, err)
		}
		f.transcript = `[{"Role":"user","Content":"hello","created_at":"2026-11-30T10:00:00Z"}]`
		var conv sessionConversation
		rec = f.get(t, "owner", adminSessionPath(f.online, aliceOnline, "/messages"))
		if err := json.Unmarshal(rec.Body.Bytes(), &conv); err != nil || conv.Total != 1 || conv.Entries[0].Text != "hello" {
			t.Fatalf("status %d, conversation %+v, err %v", rec.Code, conv, err)
		}
	})
	t.Run("follows a running session", func(t *testing.T) {
		f.events = "event: status\ndata: {\"running\":true}\n\nevent: done\ndata: {}\n\n"
		rec := f.stream(t, "owner", adminSessionPath(f.online, aliceOnline, "/events"), 300*time.Millisecond)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "event: status\ndata: {\"running\":true}") {
			t.Fatalf("status %d, stream %q", rec.Code, rec.Body.String())
		}
	})
}

func TestAdministratorOnly_MemberOpensAdminPage(t *testing.T) {
	f := newSessionsFixture(t)
	for _, path := range []string{"/sessions", "/nodes", "/access/members"} {
		t.Run("a browser gets a page back to Your sessions for "+path, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, f.h.accounts.origin+path, nil)
			req.AddCookie(&http.Cookie{Name: accountCookie, Value: f.cookies["alice"]})
			rec := httptest.NewRecorder()
			f.routes.ServeHTTP(rec, req)
			body := rec.Body.String()
			if rec.Code != http.StatusForbidden || !strings.Contains(body, `href="/access/sessions"`) || !strings.Contains(body, "<title>Owners and admins only") {
				t.Fatalf("status %d, body %.300s", rec.Code, body)
			}
			if !strings.Contains(rec.Header().Get("Content-Security-Policy"), "default-src 'none'") {
				t.Fatalf("CSP = %q", rec.Header().Get("Content-Security-Policy"))
			}
		})
	}
	t.Run("page data still gets the JSON error", func(t *testing.T) {
		rec := f.get(t, "alice", "/nodes")
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), `"Error"`) {
			t.Fatalf("status %d, body %s", rec.Code, rec.Body.String())
		}
	})
}
