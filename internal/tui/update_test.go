// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/batalabs/muxd/internal/config"
	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/hub"
)

func newTestModel(t *testing.T) Model {
	t.Helper()
	return InitialModel(nil, "test", "", "", nil, nil, false, nil, config.Preferences{}, "")
}

// scrollbackText runs cmd and joins the text of every AppendViewMsg it yields.
func scrollbackText(t *testing.T, cmd tea.Cmd) string {
	t.Helper()
	var texts []string
	for _, msg := range runCmds(t, cmd) {
		if v, ok := msg.(AppendViewMsg); ok {
			texts = append(texts, v.Text)
		}
	}
	return strings.Join(texts, "\n")
}

func TestModel_Update_RoutesMessages(t *testing.T) {
	tests := []struct {
		name  string
		setup func(*Model)
		msg   tea.Msg
		check func(t *testing.T, m Model, cmd tea.Cmd)
	}{
		{
			name: "window size updates dimensions",
			msg:  tea.WindowSizeMsg{Width: 120, Height: 40},
			check: func(t *testing.T, m Model, _ tea.Cmd) {
				if m.width != 120 || m.height != 40 {
					t.Errorf("size = %dx%d, want 120x40", m.width, m.height)
				}
			},
		},
		{
			name:  "titled message sets title and tags",
			setup: func(m *Model) { m.Session = &domain.Session{ID: "s1"} },
			msg:   TitledMsg{Title: "Fix bug", Tags: "go"},
			check: func(t *testing.T, m Model, _ tea.Cmd) {
				if m.Session.Title != "Fix bug" || m.Session.Tags != "go" || !m.titled {
					t.Errorf("session = %+v titled=%v", m.Session, m.titled)
				}
			},
		},
		{
			name: "retrying message sets tool status",
			msg:  RetryingMsg{Message: "Retrying in 2s"},
			check: func(t *testing.T, m Model, _ tea.Cmd) {
				if m.toolStatus != "Retrying in 2s" {
					t.Errorf("toolStatus = %q", m.toolStatus)
				}
			},
		},
		{
			name: "update available is recorded",
			msg:  UpdateAvailableMsg{Latest: "v9.9.9"},
			check: func(t *testing.T, m Model, _ tea.Cmd) {
				if m.updateAvailable != "v9.9.9" {
					t.Errorf("updateAvailable = %q", m.updateAvailable)
				}
			},
		},
		{
			name: "git availability is recorded",
			msg:  GitAvailableMsg{Available: true, RepoRoot: "/repo"},
			check: func(t *testing.T, m Model, _ tea.Cmd) {
				if !m.gitAvailable || m.gitRepoRoot != "/repo" {
					t.Errorf("git = %v %q", m.gitAvailable, m.gitRepoRoot)
				}
			},
		},
		{
			name: "mcp tools are recorded",
			msg:  MCPToolsMsg{Names: []string{"mcp__a__b"}},
			check: func(t *testing.T, m Model, _ tea.Cmd) {
				if len(m.mcpToolNames) != 1 {
					t.Errorf("mcpToolNames = %v", m.mcpToolNames)
				}
			},
		},
		{
			name: "batch view appends every line",
			msg:  BatchViewMsg{Lines: []string{"one", "two"}},
			check: func(t *testing.T, m Model, _ tea.Cmd) {
				if got := m.chatViewport.BlockCount(); got != 3 { // welcome banner + two lines
					t.Errorf("block count = %d, want 3", got)
				}
			},
		},
		{
			name: "session picker error is reported",
			msg:  SessionPickerMsg{Err: errors.New("boom")},
			check: func(t *testing.T, m Model, cmd tea.Cmd) {
				if got := scrollbackText(t, cmd); !strings.Contains(got, "Failed to load sessions: boom") {
					t.Errorf("scrollback = %q", got)
				}
			},
		},
		{
			name: "session picker opens with sessions",
			msg:  SessionPickerMsg{Sessions: []domain.Session{{ID: "s1"}}},
			check: func(t *testing.T, m Model, _ tea.Cmd) {
				if !m.picker.IsActive() {
					t.Error("picker not active")
				}
			},
		},
		{
			name: "empty node list is reported",
			msg:  NodePickerMsg{},
			check: func(t *testing.T, m Model, cmd tea.Cmd) {
				if got := scrollbackText(t, cmd); !strings.Contains(got, "No workers registered with the Hub.") {
					t.Errorf("scrollback = %q", got)
				}
			},
		},
		{
			name: "node picker opens with nodes",
			msg:  NodePickerMsg{Nodes: []*hub.Node{{ID: "n1", Name: "box"}}},
			check: func(t *testing.T, m Model, _ tea.Cmd) {
				if !m.nodePicker.IsActive() {
					t.Error("node picker not active")
				}
			},
		},
		{
			name:  "turn done clears turn state",
			setup: func(m *Model) { m.turnActive, m.streaming, m.toolStatus = true, true, "x" },
			msg:   TurnDoneMsg{StopReason: "end_turn"},
			check: func(t *testing.T, m Model, _ tea.Cmd) {
				if m.turnActive || m.streaming || m.toolStatus != "" {
					t.Errorf("turn state not cleared: active=%v streaming=%v status=%q", m.turnActive, m.streaming, m.toolStatus)
				}
			},
		},
		{
			name: "stream delta trims leading newlines",
			msg:  StreamDeltaMsg{Text: "\n\nhello"},
			check: func(t *testing.T, m Model, _ tea.Cmd) {
				if !m.streaming || m.streamBuf != "hello" {
					t.Errorf("streaming=%v buf=%q", m.streaming, m.streamBuf)
				}
			},
		},
		{
			name:  "stale enter debounce is ignored",
			setup: func(m *Model) { m.enterPending, m.enterSeq = true, 2 },
			msg:   enterDebounceMsg{seq: 1},
			check: func(t *testing.T, m Model, cmd tea.Cmd) {
				if !m.enterPending || cmd != nil {
					t.Errorf("enterPending=%v cmd=%v", m.enterPending, cmd != nil)
				}
			},
		},
		{
			name:  "input flush inserts buffered text",
			setup: func(m *Model) { m.inputBuf, m.inputBufTickPending = []byte("abc"), true },
			msg:   inputFlushMsg{},
			check: func(t *testing.T, m Model, _ tea.Cmd) {
				if m.input != "abc" || m.inputBufTickPending || len(m.inputBuf) != 0 {
					t.Errorf("input=%q pending=%v buf=%q", m.input, m.inputBufTickPending, m.inputBuf)
				}
			},
		},
		{
			name: "hub sync is announced",
			msg:  HubSyncMsg{Count: 3},
			check: func(t *testing.T, m Model, cmd tea.Cmd) {
				if got := scrollbackText(t, cmd); !strings.Contains(got, "synced 3 memory facts") {
					t.Errorf("scrollback = %q", got)
				}
			},
		},
		{
			name:  "think tick advances while a turn runs",
			setup: func(m *Model) { m.turnActive = true },
			msg:   thinkTickMsg{},
			check: func(t *testing.T, m Model, cmd tea.Cmd) {
				if cmd == nil {
					t.Error("expected another tick")
				}
			},
		},
		{
			name: "remote files without a picker are ignored",
			msg:  remoteFilesMsg{path: "/x"},
			check: func(t *testing.T, m Model, cmd tea.Cmd) {
				if cmd != nil || m.remoteFilePicker != nil {
					t.Error("expected no effect")
				}
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := newTestModel(t)
			if tc.setup != nil {
				tc.setup(&m)
			}
			next, cmd := m.Update(tc.msg)
			tc.check(t, next.(Model), cmd)
		})
	}
}
