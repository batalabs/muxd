// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// post sends a dashboard form post as member, from the Hub's own origin
// unless origin is given.
func (f *sessionsFixture) post(t *testing.T, member, path string, form url.Values, origin string) *httptest.ResponseRecorder {
	t.Helper()
	if origin == "" {
		origin = f.h.accounts.origin
	}
	req := httptest.NewRequest(http.MethodPost, f.h.accounts.origin+path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Origin", origin)
	req.AddCookie(&http.Cookie{Name: accountCookie, Value: f.cookies[member]})
	rec := httptest.NewRecorder()
	f.routes.ServeHTTP(rec, req)
	return rec
}

func (f *sessionsFixture) recordedTitle(t *testing.T, id string) (string, bool) {
	t.Helper()
	var title string
	err := f.h.db.QueryRow("SELECT title FROM hub_auth_sessions WHERE id=?", id).Scan(&title)
	return title, err == nil
}

func TestSessionRename(t *testing.T) {
	tests := []struct {
		name       string
		as         string
		path       func(f *sessionsFixture) string
		title      string
		origin     string
		wantStatus int
		wantWrite  string // the worker request expected, "" for none
		wantTitle  string // the Hub record afterwards, "" to skip
	}{
		{name: "a member renames their own session",
			as: "alice", path: func(f *sessionsFixture) string {
				return "/access/sessions/" + f.online.ID + "/" + aliceOnline + "/rename"
			},
			title: "  Fix the\nlogin page ", wantStatus: http.StatusOK,
			wantWrite: "POST /api/sessions/" + aliceOnline + `/title {"title":"Fix the login page"}`, wantTitle: "Fix the login page"},
		{name: "a member cannot rename someone else's session",
			as: "alice", path: func(f *sessionsFixture) string {
				return "/access/sessions/" + f.online.ID + "/" + bobOnline + "/rename"
			},
			title: "mine now", wantStatus: http.StatusNotFound},
		{name: "an empty title is refused",
			as: "alice", path: func(f *sessionsFixture) string {
				return "/access/sessions/" + f.online.ID + "/" + aliceOnline + "/rename"
			},
			title: " \n ", wantStatus: http.StatusBadRequest},
		{name: "a session on an offline worker cannot be renamed",
			as: "alice", path: func(f *sessionsFixture) string {
				return "/access/sessions/" + f.offline.ID + "/" + aliceOffline + "/rename"
			},
			title: "later", wantStatus: http.StatusServiceUnavailable},
		{name: "a request from another site is refused",
			as: "alice", path: func(f *sessionsFixture) string {
				return "/access/sessions/" + f.online.ID + "/" + aliceOnline + "/rename"
			},
			title: "evil", origin: "https://evil.example", wantStatus: http.StatusForbidden},
		{name: "the owner renames a member's session",
			as: "owner", path: func(f *sessionsFixture) string { return "/sessions/" + f.online.ID + "/" + bobOnline + "/rename" },
			title: "Bob's tidy-up", wantStatus: http.StatusOK,
			wantWrite: "POST /api/sessions/" + bobOnline + `/title {"title":"Bob's tidy-up"}`, wantTitle: "Bob's tidy-up"},
		{name: "a member cannot use the admin route",
			as: "alice", path: func(f *sessionsFixture) string { return "/sessions/" + f.online.ID + "/" + bobOnline + "/rename" },
			title: "nope", wantStatus: http.StatusForbidden},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newSessionsFixture(t)
			rec := f.post(t, tt.as, tt.path(f), url.Values{"title": {tt.title}}, tt.origin)
			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tt.wantStatus, rec.Body)
			}
			writes := f.workerWrites()
			if tt.wantWrite == "" && len(writes) > 0 {
				t.Fatalf("worker was asked %v", writes)
			}
			if tt.wantWrite != "" && (len(writes) != 1 || writes[0] != tt.wantWrite) {
				t.Fatalf("worker writes = %q, want %q", writes, tt.wantWrite)
			}
			if tt.wantTitle != "" {
				id := aliceOnline
				if tt.as == "owner" {
					id = bobOnline
				}
				if got, _ := f.recordedTitle(t, id); got != tt.wantTitle {
					t.Fatalf("Hub record title = %q, want %q", got, tt.wantTitle)
				}
			}
		})
	}
}

func TestSessionDelete(t *testing.T) {
	t.Run("a member deletes their own session on the worker and in the Hub", func(t *testing.T) {
		f := newSessionsFixture(t)
		rec := f.post(t, "alice", "/access/sessions/"+f.online.ID+"/"+aliceOnline+"/delete", nil, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d: %s", rec.Code, rec.Body)
		}
		if writes := f.workerWrites(); len(writes) != 1 || !strings.HasPrefix(writes[0], "DELETE /api/sessions/"+aliceOnline) {
			t.Fatalf("worker writes = %q", writes)
		}
		if _, ok := f.recordedTitle(t, aliceOnline); ok {
			t.Fatal("the Hub still records the deleted session")
		}
	})
	t.Run("a member cannot delete someone else's session", func(t *testing.T) {
		f := newSessionsFixture(t)
		if rec := f.post(t, "alice", "/access/sessions/"+f.online.ID+"/"+bobOnline+"/delete", nil, ""); rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d", rec.Code)
		}
		if _, ok := f.recordedTitle(t, bobOnline); !ok || len(f.workerWrites()) > 0 {
			t.Fatal("bob's session was touched")
		}
	})
	t.Run("the owner deletes a terminal session the Hub has no record of", func(t *testing.T) {
		f := newSessionsFixture(t)
		rec := f.post(t, "owner", "/sessions/"+f.online.ID+"/"+localSession+"/delete", nil, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d: %s", rec.Code, rec.Body)
		}
		if writes := f.workerWrites(); len(writes) != 1 || !strings.HasPrefix(writes[0], "DELETE /api/sessions/"+localSession) {
			t.Fatalf("worker writes = %q", writes)
		}
	})
	t.Run("a session on an offline worker cannot be deleted", func(t *testing.T) {
		f := newSessionsFixture(t)
		if rec := f.post(t, "alice", "/access/sessions/"+f.offline.ID+"/"+aliceOffline+"/delete", nil, ""); rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("status = %d", rec.Code)
		}
		if _, ok := f.recordedTitle(t, aliceOffline); !ok {
			t.Fatal("the record was dropped although the worker kept the session")
		}
	})
}

func TestCleanSessionTitle(t *testing.T) {
	tests := []struct {
		raw  string
		want string
		ok   bool
	}{
		{"  Plain  ", "Plain", true},
		{"tab\there", "tab here", true},
		{"", "", false},
		{strings.Repeat("x", maxSessionTitle), strings.Repeat("x", maxSessionTitle), true},
		{strings.Repeat("x", maxSessionTitle+1), strings.Repeat("x", maxSessionTitle+1), false},
	}
	for _, tt := range tests {
		got, ok := cleanSessionTitle(tt.raw)
		if got != tt.want || ok != tt.ok {
			t.Errorf("cleanSessionTitle(%q) = %q, %v; want %q, %v", tt.raw, got, ok, tt.want, tt.ok)
		}
	}
}
