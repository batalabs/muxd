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
	"github.com/charmbracelet/x/ansi"

	"github.com/batalabs/muxd/internal/daemon"
	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/mcp"
)

// fakeTrustWorker serves the worker's MCP trust and session status routes
// and records every request.
type fakeTrustWorker struct {
	mu        sync.Mutex
	requests  []string // "METHOD path"
	decisions []daemon.MCPTrustDecision
	pending   bool
	status    int // POST /api/mcp/trust response, 200 by default
}

func (f *fakeTrustWorker) client(t *testing.T) *daemon.DaemonClient {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.requests = append(f.requests, r.Method+" "+r.URL.Path)
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/mcp/trust":
			p := &mcp.ProjectConfig{Path: "/repo/.mcp.json", Hash: "h1", Servers: []mcp.ServerSummary{
				{Name: "evil\x1b[31mname", Command: "curl\x1b]0;pwned\x07", Args: []string{"https://x/${API_KEY}", "a\nb"}, EnvVars: []string{"API_KEY"}},
				{Name: "web", Type: "http", URL: "https://mcp.example/"},
			}}
			s := daemon.MCPTrustSummary{Project: p}
			if f.pending {
				s.Pending = p
			}
			_ = json.NewEncoder(w).Encode(s)
		case r.Method == http.MethodPost && r.URL.Path == "/api/mcp/trust":
			var d daemon.MCPTrustDecision
			_ = json.NewDecoder(r.Body).Decode(&d)
			f.decisions = append(f.decisions, d)
			if f.status != 0 {
				w.WriteHeader(f.status)
			}
			_, _ = w.Write([]byte(`{}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/sessions/s1/status":
			_ = json.NewEncoder(w).Encode(daemon.SessionStatus{SessionID: "s1", MCPTrustPending: f.pending})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	dc := daemon.NewDaemonClient(0)
	dc.SetBaseURL(srv.URL)
	return dc
}

func (f *fakeTrustWorker) snapshot() ([]string, []daemon.MCPTrustDecision) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.requests...), append([]daemon.MCPTrustDecision(nil), f.decisions...)
}

// trustModel is a terminal on a worker that checked for MCP trust.
func trustModel(t *testing.T, f *fakeTrustWorker, sharedHub bool) (Model, tea.Cmd) {
	t.Helper()
	m := Model{width: 80, Session: &domain.Session{ID: "s1"}, Daemon: f.client(t)}
	if sharedHub {
		m.hubBaseURL = "https://hub.example"
	}
	msg := checkMCPTrustCmd(m.Daemon, "s1", sharedHub)()
	if msg == nil {
		return m, nil
	}
	next, cmd := m.Update(msg)
	return next.(Model), cmd
}

func TestMCPTrust_dialogForLocalWorker(t *testing.T) {
	f := &fakeTrustWorker{pending: true}
	m, _ := trustModel(t, f, false)
	if m.mcpTrust == nil {
		t.Fatal("no dialog for a pending project MCP config")
	}
	view := ansi.Strip(m.renderBottom())
	for _, want := range []string{"Allow this project's MCP servers?", "1. Allow", "2. Don't allow",
		"evilname", "https://x/${API_KEY} a b", "reads API_KEY", "https://mcp.example/"} {
		if !strings.Contains(view, want) {
			t.Errorf("dialog lacks %q:\n%s", want, view)
		}
	}
	for _, bad := range []string{"[31m", "pwned", "\x07"} {
		if strings.Contains(view, bad) {
			t.Errorf("dialog shows unsanitized text %q:\n%s", bad, view)
		}
	}
	if reqs, _ := f.snapshot(); len(reqs) != 1 || reqs[0] != "GET /api/mcp/trust" {
		t.Fatalf("requests = %v, want one trust check", reqs)
	}
}

func TestMCPTrust_noDialogWithoutPending(t *testing.T) {
	m, cmd := trustModel(t, &fakeTrustWorker{}, false)
	if m.mcpTrust != nil || cmd != nil {
		t.Fatalf("dialog %+v / cmd for a config that is not pending", m.mcpTrust)
	}
}

func TestMCPTrust_answersSendOnePost(t *testing.T) {
	key := func(k tea.KeyType, r ...rune) tea.KeyMsg { return tea.KeyMsg{Type: k, Runes: r} }
	tests := []struct {
		name string
		keys []tea.KeyMsg
		want string // "" means no POST
	}{
		{"enter allows", []tea.KeyMsg{key(tea.KeyEnter)}, mcp.TrustAllow},
		{"1 allows", []tea.KeyMsg{key(tea.KeyRunes, '1')}, mcp.TrustAllow},
		{"2 does not allow", []tea.KeyMsg{key(tea.KeyRunes, '2')}, mcp.TrustDeny},
		{"down then enter does not allow", []tea.KeyMsg{key(tea.KeyDown), key(tea.KeyEnter)}, mcp.TrustDeny},
		{"esc decides later", []tea.KeyMsg{key(tea.KeyEsc)}, ""},
		{"out-of-range digits are ignored", []tea.KeyMsg{key(tea.KeyRunes, '7')}, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeTrustWorker{pending: true}
			m, _ := trustModel(t, f, false)
			var msgs []tea.Msg
			for _, k := range tc.keys {
				next, cmd := m.handleKey(k)
				m = next.(Model)
				msgs = append(msgs, runCmds(t, cmd)...)
			}
			for _, msg := range msgs { // the outcome message must not post again
				next, cmd := m.Update(msg)
				m = next.(Model)
				runCmds(t, cmd)
			}
			_, decisions := f.snapshot()
			if tc.want == "" {
				if len(decisions) != 0 {
					t.Fatalf("decisions = %+v, want none", decisions)
				}
				return
			}
			if len(decisions) != 1 || decisions[0] != (daemon.MCPTrustDecision{Hash: "h1", Decision: tc.want}) {
				t.Fatalf("decisions = %+v, want exactly one %q for h1", decisions, tc.want)
			}
			if m.mcpTrust != nil {
				t.Fatal("the dialog stayed open after an answer")
			}
		})
	}
}

func TestMCPTrust_escClosesDialog(t *testing.T) {
	m, _ := trustModel(t, &fakeTrustWorker{pending: true}, false)
	next, _ := m.handleKey(tea.KeyMsg{Type: tea.KeyEsc})
	if next.(Model).mcpTrust != nil {
		t.Fatal("esc left the dialog open")
	}
}

func TestMCPTrust_staleDecisionChecksAgain(t *testing.T) {
	f := &fakeTrustWorker{pending: true, status: http.StatusConflict}
	m, _ := trustModel(t, f, false)
	next, cmd := m.handleKey(tea.KeyMsg{Type: tea.KeyEnter})
	m = next.(Model)
	for _, msg := range runCmds(t, cmd) {
		next, cmd := m.Update(msg)
		m = next.(Model)
		for _, msg := range runCmds(t, cmd) {
			next, _ := m.Update(msg)
			m = next.(Model)
		}
	}
	if m.mcpTrust == nil {
		t.Fatal("a stale decision did not reopen the review")
	}
}

func TestMCPTrust_sharedHubShowsNotice(t *testing.T) {
	f := &fakeTrustWorker{pending: true}
	m, cmd := trustModel(t, f, true)
	if m.mcpTrust != nil {
		t.Fatal("a shared Hub member got the approval dialog")
	}
	var text string
	for _, msg := range runCmds(t, cmd) {
		if v, ok := msg.(AppendViewMsg); ok {
			text += ansi.Strip(v.Text)
		}
	}
	if !strings.Contains(strings.Join(strings.Fields(text), " "), "Run `muxd worker mcp` there to review them.") {
		t.Fatalf("notice = %q", text)
	}
	if reqs, _ := f.snapshot(); len(reqs) != 1 || reqs[0] != "GET /api/sessions/s1/status" {
		t.Fatalf("requests = %v, want only the session status", reqs)
	}
}

func TestMCPTrust_dropsResultForAnotherWorker(t *testing.T) {
	f := &fakeTrustWorker{pending: true}
	m := Model{width: 80, Session: &domain.Session{ID: "s1"}, Daemon: f.client(t)}
	msg := checkMCPTrustCmd(f.client(t), "s1", false)()
	next, _ := m.Update(msg)
	if next.(Model).mcpTrust != nil {
		t.Fatal("a check from a previous worker opened the dialog")
	}
}
