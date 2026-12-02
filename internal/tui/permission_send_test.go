// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/batalabs/muxd/internal/config"
	"github.com/batalabs/muxd/internal/daemon"
)

// TestModel_PermissionAnswerReachesWorker checks that each way of closing
// the permission dialog sends the matching answer for the pending ask, so the
// worker's turn resumes instead of waiting.
func TestModel_PermissionAnswerReachesWorker(t *testing.T) {
	tests := []struct {
		name string
		key  tea.KeyMsg
		want string
	}{
		{"esc answers no", tea.KeyMsg{Type: tea.KeyEsc}, "deny"},
		{"enter answers yes", tea.KeyMsg{Type: tea.KeyEnter}, "allow"},
		{"the last digit answers no", tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'2'}}, "deny"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			var got map[string]string
			var path string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				path = r.URL.Path
				_ = json.NewDecoder(r.Body).Decode(&got)
				w.WriteHeader(http.StatusOK)
			}))
			t.Cleanup(srv.Close)
			m := permModel("bash")
			dc := daemon.NewDaemonClient(0)
			dc.SetBaseURL(srv.URL)
			m.Daemon = dc

			_, cmd := m.handleKey(tc.key)
			runCmds(t, cmd)
			mu.Lock()
			defer mu.Unlock()
			if path != "/api/sessions/s1/ask-response" || got["ask_id"] != "a1" || got["answer"] != tc.want {
				t.Errorf("worker got %s %v, want answer %q for ask a1", path, got, tc.want)
			}
		})
	}
}

// TestModel_PermissionAcceptEditsIsSessionOnly checks that "don't ask again
// for edits in this session" sets the session override on the worker before
// approving, and never changes the saved permission mode.
func TestModel_PermissionAcceptEditsIsSessionOnly(t *testing.T) {
	tests := []struct {
		name       string
		permStatus int
		wantNotice string
	}{
		{"worker applies the override", http.StatusOK, "rest of this session"},
		{"older worker approves this edit only", http.StatusNotFound, "this edit only"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			isolateConfig(t)
			var mu sync.Mutex
			var calls []string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body map[string]string
				_ = json.NewDecoder(r.Body).Decode(&body)
				mu.Lock()
				calls = append(calls, r.Method+" "+r.URL.Path+" "+body["mode"]+body["answer"])
				mu.Unlock()
				if r.URL.Path == "/api/sessions/s1/permissions" {
					w.WriteHeader(tc.permStatus)
					return
				}
				w.WriteHeader(http.StatusOK)
			}))
			t.Cleanup(srv.Close)
			m := permModel("file_edit")
			dc := daemon.NewDaemonClient(0)
			dc.SetBaseURL(srv.URL)
			m.Daemon = dc

			next, cmd := m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'2'}})
			var notice string
			for _, msg := range runCmds(t, cmd) {
				if msg == nil {
					continue
				}
				_, follow := next.(Model).Update(msg)
				notice += scrollbackText(t, follow)
			}
			mu.Lock()
			defer mu.Unlock()
			want := []string{
				"POST /api/sessions/s1/permissions accept-edits",
				"POST /api/sessions/s1/ask-response allow",
			}
			if strings.Join(calls, "\n") != strings.Join(want, "\n") {
				t.Fatalf("worker calls:\n%s\nwant:\n%s", strings.Join(calls, "\n"), strings.Join(want, "\n"))
			}
			if got := next.(Model).Prefs.PermissionsMode; got != "" {
				t.Errorf("terminal saved mode = %q, want unchanged", got)
			}
			if got := config.LoadPreferences().PermissionsMode; got != "" {
				t.Errorf("config.json mode = %q, want unchanged", got)
			}
			if !strings.Contains(notice, tc.wantNotice) {
				t.Errorf("notice = %q, want it to mention %q", notice, tc.wantNotice)
			}
		})
	}
}
