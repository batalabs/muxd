// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/batalabs/muxd/internal/daemon"
	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/hub"
)

// slowWorker is a fake worker whose every request waits until release is
// closed, so any call made inline from Update would hang the test.
type slowWorker struct {
	client    *daemon.DaemonClient
	release   chan struct{}
	releaseFn func() // lets every waiting request through

	mu   sync.Mutex
	hits []string
}

func newSlowWorker(t *testing.T) *slowWorker {
	t.Helper()
	w := &slowWorker{release: make(chan struct{})}
	writeJSON := func(rw http.ResponseWriter, v any) {
		rw.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(rw).Encode(v); err != nil {
			t.Errorf("encoding response: %v", err)
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/sessions", func(rw http.ResponseWriter, _ *http.Request) {
		writeJSON(rw, map[string]string{"session_id": "new1"})
	})
	mux.HandleFunc("GET /api/sessions/{id}", func(rw http.ResponseWriter, r *http.Request) {
		writeJSON(rw, domain.Session{ID: r.PathValue("id"), Title: "Worker session", InputTokens: 7})
	})
	mux.HandleFunc("GET /api/sessions/{id}/messages", func(rw http.ResponseWriter, _ *http.Request) {
		writeJSON(rw, []map[string]string{{"role": "user", "content": "hi"}, {"role": "assistant", "content": "hello"}})
	})
	mux.HandleFunc("GET /api/sessions/{id}/status", func(rw http.ResponseWriter, _ *http.Request) {
		writeJSON(rw, map[string]bool{"agent_running": true})
	})
	mux.HandleFunc("POST /api/sessions/{id}/title", func(rw http.ResponseWriter, _ *http.Request) {
		writeJSON(rw, map[string]string{})
	})
	mux.HandleFunc("POST /api/config", func(rw http.ResponseWriter, _ *http.Request) {
		writeJSON(rw, map[string]string{"status": "ok"})
	})
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		select {
		case <-w.release:
		case <-r.Context().Done():
			return
		}
		w.mu.Lock()
		w.hits = append(w.hits, r.Method+" "+r.URL.Path)
		w.mu.Unlock()
		mux.ServeHTTP(rw, r)
	}))
	var once sync.Once
	t.Cleanup(func() {
		once.Do(func() { close(w.release) })
		srv.Close()
	})
	w.client = daemon.NewDaemonClient(0)
	w.client.SetBaseURL(srv.URL)
	w.releaseFn = func() { once.Do(func() { close(w.release) }) }
	return w
}

func (w *slowWorker) hit(path string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, h := range w.hits {
		if h == path {
			return true
		}
	}
	return false
}

// mustNotBlock runs f and fails the test if it does not return promptly.
func mustNotBlock[T any](t *testing.T, f func() T) T {
	t.Helper()
	done := make(chan T, 1)
	go func() { done <- f() }()
	select {
	case v := <-done:
		return v
	case <-time.After(2 * time.Second):
		t.Fatal("handler blocked on the worker")
		var zero T
		return zero
	}
}

type updateResult struct {
	m   Model
	cmd tea.Cmd
}

func TestModel_WorkerCommandsDoNotBlockUpdate(t *testing.T) {
	tests := []struct {
		name    string
		command string
		check   func(t *testing.T, w *slowWorker, m Model, cmd tea.Cmd)
	}{
		{
			name:    "new starts a session",
			command: "/new",
			check: func(t *testing.T, _ *slowWorker, m Model, cmd tea.Cmd) {
				if m.Session.ID != "new1" {
					t.Errorf("session = %q, want new1", m.Session.ID)
				}
				if got := scrollbackText(t, cmd); !strings.Contains(got, "New session started.") {
					t.Errorf("scrollback = %q", got)
				}
			},
		},
		{
			name:    "continue resumes a session",
			command: "/continue other",
			check: func(t *testing.T, _ *slowWorker, m Model, cmd tea.Cmd) {
				if m.Session.ID != "other" || !m.resuming || m.inputTokens != 7 {
					t.Errorf("session=%q resuming=%v tokens=%d", m.Session.ID, m.resuming, m.inputTokens)
				}
				if cmd == nil {
					t.Error("expected history to load")
				}
			},
		},
		{
			name:    "refresh prints new messages and restores activity",
			command: "/refresh",
			check: func(t *testing.T, _ *slowWorker, m Model, cmd tea.Cmd) {
				if len(m.messages) != 2 || !m.turnActive {
					t.Errorf("messages=%d turnActive=%v", len(m.messages), m.turnActive)
				}
				if got := scrollbackText(t, cmd); !strings.Contains(got, "hello") {
					t.Errorf("scrollback = %q", got)
				}
			},
		},
		{
			name:    "permissions applies the mode",
			command: "/permissions full-auto",
			check: func(t *testing.T, _ *slowWorker, m Model, cmd tea.Cmd) {
				if got := scrollbackText(t, cmd); !strings.Contains(got, "Permission mode set to: full-auto") {
					t.Errorf("scrollback = %q", got)
				}
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			w := newSlowWorker(t)
			m := newTestModel(t)
			m.Daemon = w.client
			m.Session = &domain.Session{ID: "s1"}

			res := mustNotBlock(t, func() updateResult {
				next, cmd := m.handleSlashCommand(tc.command)
				return updateResult{next.(Model), cmd}
			})
			if res.cmd == nil {
				t.Fatal("expected a command for the worker request")
			}
			if res.m.pendingWork == "" {
				t.Error("expected a working status while the request runs")
			}

			w.releaseFn()
			next, cmd := res.m.Update(res.cmd())
			got := next.(Model)
			if got.pendingWork != "" {
				t.Errorf("pendingWork = %q after the result arrived", got.pendingWork)
			}
			tc.check(t, w, got, cmd)
		})
	}
}

func TestModel_WorkerWritesDoNotBlockUpdate(t *testing.T) {
	tests := []struct {
		name string
		run  func(m Model) (tea.Model, tea.Cmd)
		hit  string
	}{
		{
			name: "rename",
			run:  func(m Model) (tea.Model, tea.Cmd) { return m.handleSlashCommand("/rename New title") },
			hit:  "POST /api/sessions/s1/title",
		},
		{
			name: "config set",
			run:  func(m Model) (tea.Model, tea.Cmd) { return m.handleSlashCommand("/config set theme.spinner globe") },
			hit:  "POST /api/config",
		},
		{
			name: "tools disable",
			run:  func(m Model) (tea.Model, tea.Cmd) { return m.handleSlashCommand("/tools disable bash") },
			hit:  "POST /api/config",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			w := newSlowWorker(t)
			m := newTestModel(t)
			m.Daemon = w.client
			m.Session = &domain.Session{ID: "s1"}

			res := mustNotBlock(t, func() updateResult {
				next, cmd := tc.run(m)
				return updateResult{next.(Model), cmd}
			})
			if res.cmd == nil {
				t.Fatal("expected a command for the worker write")
			}
			w.releaseFn()
			runCmds(t, res.cmd)
			if !w.hit(tc.hit) {
				t.Errorf("worker did not receive %s", tc.hit)
			}
		})
	}
}

func TestModel_RenameUpdatesTitleImmediately(t *testing.T) {
	w := newSlowWorker(t)
	m := newTestModel(t)
	m.Daemon = w.client
	m.Session = &domain.Session{ID: "s1"}

	res := mustNotBlock(t, func() updateResult {
		next, cmd := m.handleSlashCommand("/rename New title")
		return updateResult{next.(Model), cmd}
	})
	if res.m.Session.Title != "New title" || !res.m.titled {
		t.Errorf("title=%q titled=%v", res.m.Session.Title, res.m.titled)
	}
}

func TestModel_LoadSessionHistoryAppliesMessages(t *testing.T) {
	w := newSlowWorker(t)
	w.releaseFn()
	m := newTestModel(t)
	m.Daemon = w.client
	m.Session = &domain.Session{ID: "s1"}
	m.resuming = true

	next, cmd := m.Update(m.loadSessionHistory()())
	got := next.(Model)
	if len(got.messages) != 2 || got.resuming || !got.titled {
		t.Errorf("messages=%d resuming=%v titled=%v", len(got.messages), got.resuming, got.titled)
	}
	if len(got.history) != 1 || got.history[0] != "hi" {
		t.Errorf("history = %v", got.history)
	}
	if text := scrollbackText(t, cmd); !strings.Contains(text, "Resumed:") {
		t.Errorf("scrollback = %q", text)
	}
}

func TestModel_StaleWorkerResultsAreIgnored(t *testing.T) {
	other := &domain.Session{ID: "other", Title: "Other"}
	msgs := []domain.TranscriptMessage{{Role: "user", Content: "hi"}}
	tests := []struct {
		name string
		msg  tea.Msg
		// pending reports whether the request showed a working status that
		// its result must clear even when stale.
		pending bool
	}{
		{name: "new", msg: sessionStartedMsg{fromID: "s1", session: other}, pending: true},
		{name: "new failure", msg: sessionStartedMsg{fromID: "s1", failure: "Failed to create session: boom"}, pending: true},
		{name: "continue", msg: sessionResumedMsg{fromID: "s1", targetID: "other", session: other}, pending: true},
		{name: "refresh", msg: sessionRefreshedMsg{sessionID: "s1", msgs: msgs, agentRunning: true}, pending: true},
		{name: "history", msg: historyBatchMsg{sessionID: "s1", lines: []string{"old"}, msgs: msgs}},
		{name: "recovery", msg: sessionRecoveredMsg{fromID: "s1", cause: errors.New("session not found"), session: other}, pending: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := newTestModel(t)
			m.Session = &domain.Session{ID: "s2"} // the user switched sessions
			if tc.pending {
				m.pendingWork = "Working…"
			}

			next, cmd := m.Update(tc.msg)
			got := next.(Model)
			if got.Session.ID != "s2" || got.messages != nil || got.turnActive {
				t.Errorf("stale result applied: session=%q messages=%d turnActive=%v", got.Session.ID, len(got.messages), got.turnActive)
			}
			if cmd != nil {
				t.Error("stale result produced a command")
			}
			if got.pendingWork != "" {
				t.Errorf("pendingWork = %q", got.pendingWork)
			}
		})
	}
}

func TestModel_SessionRecoveryResubmits(t *testing.T) {
	tests := []struct {
		name       string
		msg        sessionRecoveredMsg
		wantID     string
		wantActive bool
		wantText   string
	}{
		{
			name:       "recovered session resubmits",
			msg:        sessionRecoveredMsg{fromID: "s1", cause: errors.New("session not found"), session: &domain.Session{ID: "recovered1"}},
			wantID:     "recovered1",
			wantActive: true,
			wantText:   "Session recovered",
		},
		{
			name:     "failed recovery explains the loss",
			msg:      sessionRecoveredMsg{fromID: "s1", cause: errors.New("session not found"), err: errors.New("worker down")},
			wantID:   "s1",
			wantText: "session may have been lost",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			w := newSlowWorker(t)
			m := newTestModel(t)
			m.Daemon = w.client
			m.Session = &domain.Session{ID: "s1"}
			m.lastSubmitText = "retry me"

			next, cmd := m.Update(tc.msg)
			got := next.(Model)
			if got.Session.ID != tc.wantID || got.turnActive != tc.wantActive {
				t.Errorf("session=%q turnActive=%v", got.Session.ID, got.turnActive)
			}
			if cmd == nil {
				t.Fatal("expected a command")
			}
			// Only the scrollback notice is inspected: running the batch would
			// start streaming against the fake worker.
			batch, ok := cmd().(tea.BatchMsg)
			if !ok {
				batch = tea.BatchMsg{cmd}
			}
			if text := scrollbackText(t, batch[0]); !strings.Contains(text, tc.wantText) {
				t.Errorf("scrollback = %q", text)
			}
		})
	}
}

func TestModel_StreamSessionLossRecoversWithoutBlocking(t *testing.T) {
	w := newSlowWorker(t)
	m := newTestModel(t)
	m.Daemon = w.client
	m.Session = &domain.Session{ID: "s1"}
	m.lastSubmitText = "retry me"

	res := mustNotBlock(t, func() updateResult {
		next, cmd := m.Update(StreamDoneMsg{Err: errors.New("session not found")})
		return updateResult{next.(Model), cmd}
	})
	if res.cmd == nil || res.m.pendingWork == "" {
		t.Fatalf("cmd=%v pendingWork=%q", res.cmd != nil, res.m.pendingWork)
	}
	w.releaseFn()
	msg, ok := res.cmd().(sessionRecoveredMsg)
	if !ok || msg.err != nil || msg.session == nil || msg.session.ID != "new1" {
		t.Errorf("recovery result = %+v", msg)
	}
}

func TestModel_PermissionsResultKeepsNewerMode(t *testing.T) {
	m := newTestModel(t)
	m.Prefs.PermissionsMode = "ask" // changed again after the failed request
	next, _ := m.Update(permissionsAppliedMsg{mode: "full-auto", prevMode: "accept-edits", err: errors.New("down")})
	if got := next.(Model).Prefs.PermissionsMode; got != "ask" {
		t.Errorf("mode = %q, want the newer mode kept", got)
	}
}

func TestModel_SelectHubNodeDoesNotBlock(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(func() {
		close(release)
		srv.Close()
	})
	m := newTestModel(t)
	m.hubBaseURL = srv.URL
	node := &hub.Node{ID: "n1", Name: "box", Status: hub.StatusOnline, Workspace: "/w"}

	res := mustNotBlock(t, func() updateResult {
		next, cmd := m.selectHubNode(node)
		return updateResult{next.(Model), cmd}
	})
	if res.cmd == nil || res.m.accountPicker == nil || !res.m.accountPicker.loading {
		t.Errorf("cmd=%v picker=%+v", res.cmd != nil, res.m.accountPicker)
	}
}
