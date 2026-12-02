// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"net/http/httptest"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/batalabs/muxd/internal/daemon"
	"github.com/batalabs/muxd/internal/domain"
)

// runCmds executes cmd and any batched commands, returning every message.
func runCmds(t *testing.T, cmd tea.Cmd) []tea.Msg {
	t.Helper()
	if cmd == nil {
		return nil
	}
	msg := cmd()
	batch, ok := msg.(tea.BatchMsg)
	if !ok {
		return []tea.Msg{msg}
	}
	var msgs []tea.Msg
	for _, c := range batch {
		msgs = append(msgs, runCmds(t, c)...)
	}
	return msgs
}

func TestModel_HandleKey_CancelReportsFailure(t *testing.T) {
	// A worker that has gone away: Cancel fails with a connection error.
	srv := httptest.NewServer(nil)
	deadURL := srv.URL
	srv.Close()

	tests := []struct {
		name string
		key  tea.KeyMsg
		set  func(*Model)
	}{
		{name: "esc during turn", key: tea.KeyMsg{Type: tea.KeyEsc}, set: func(m *Model) { m.turnActive = true }},
		{name: "ctrl+c during turn", key: tea.KeyMsg{Type: tea.KeyCtrlC}, set: func(m *Model) { m.turnActive = true }},
		{name: "esc during ask", key: tea.KeyMsg{Type: tea.KeyEsc}, set: func(m *Model) { m.pendingAsk = true }},
		{name: "ctrl+c during ask", key: tea.KeyMsg{Type: tea.KeyCtrlC}, set: func(m *Model) { m.pendingAsk = true }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			client := daemon.NewDaemonClient(0)
			client.SetBaseURL(deadURL)
			m := Model{Daemon: client, Session: &domain.Session{ID: "s1"}}
			tc.set(&m)

			_, cmd := m.handleKey(tc.key)

			var texts []string
			for _, msg := range runCmds(t, cmd) {
				if v, ok := msg.(AppendViewMsg); ok {
					texts = append(texts, v.Text)
				}
			}
			joined := strings.Join(texts, "\n")
			if !strings.Contains(joined, "Agent loop canceled.") {
				t.Errorf("missing cancel notice, got %q", joined)
			}
			if !strings.Contains(joined, "Cancel failed") {
				t.Errorf("cancel error was not reported, got %q", joined)
			}
		})
	}
}

func TestModel_GeneratedTitleIsInternal(t *testing.T) {
	m := Model{Session: &domain.Session{ID: "s1", Title: "New Session"}}
	next, cmd := m.handleToolStatus(ToolStatusMsg{Name: titleToolName})
	if cmd != nil || len(next.(Model).recentTools) != 0 || next.(Model).turnToolCount != 0 {
		t.Fatal("the title step was treated as a user-visible tool")
	}
	next, cmd = next.(Model).handleToolResult(ToolResultMsg{Name: titleToolName, Result: "Fix the login bug (model: fixture)"})
	if cmd != nil {
		t.Fatal("the title step printed to the conversation")
	}
	if got := next.(Model).Session.Title; got != "Fix the login bug" {
		t.Fatalf("session title = %q, want %q", got, "Fix the login bug")
	}
}
