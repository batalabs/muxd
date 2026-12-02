// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/batalabs/muxd/internal/domain"
)

func runeKey(s string) tea.KeyMsg {
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}
}

func TestModel_HandleKey_Modes(t *testing.T) {
	tests := []struct {
		name  string
		setup func(*Model)
		key   tea.KeyMsg
		check func(t *testing.T, m Model, cmd tea.Cmd)
	}{
		{
			name:  "session picker receives keys first",
			setup: func(m *Model) { m.picker = NewSessionPicker([]domain.Session{{ID: "s1"}, {ID: "s2"}}) },
			key:   tea.KeyMsg{Type: tea.KeyEsc},
			check: func(t *testing.T, m Model, _ tea.Cmd) {
				if m.picker != nil {
					t.Error("esc should close the session picker")
				}
			},
		},
		{
			name:  "shell mode receives keys",
			setup: func(m *Model) { m.shellActive = true },
			key:   runeKey("l"),
			check: func(t *testing.T, m Model, _ tea.Cmd) {
				if m.shellInput != "l" || m.input != "" {
					t.Errorf("shellInput=%q input=%q", m.shellInput, m.input)
				}
			},
		},
		{
			name: "ctrl+s enters copy mode",
			key:  tea.KeyMsg{Type: tea.KeyCtrlS},
			check: func(t *testing.T, m Model, cmd tea.Cmd) {
				if !m.copyMode || cmd == nil {
					t.Errorf("copyMode=%v cmd=%v", m.copyMode, cmd != nil)
				}
			},
		},
		{
			name:  "esc leaves copy mode",
			setup: func(m *Model) { m.copyMode = true },
			key:   tea.KeyMsg{Type: tea.KeyEsc},
			check: func(t *testing.T, m Model, _ tea.Cmd) {
				if m.copyMode {
					t.Error("copy mode still on")
				}
			},
		},
		{
			name: "f2 toggles the right pane",
			key:  tea.KeyMsg{Type: tea.KeyF2},
			check: func(t *testing.T, m Model, _ tea.Cmd) {
				if m.rightPaneState == rightPaneHidden {
					t.Error("right pane still hidden")
				}
			},
		},
		{
			name: "colon on empty input opens the command bar",
			key:  runeKey(":"),
			check: func(t *testing.T, m Model, _ tea.Cmd) {
				if !m.commandBarActive {
					t.Error("command bar not open")
				}
			},
		},
		{
			name:  "runes go to the command bar",
			setup: func(m *Model) { *m = openCommandBar(*m) },
			key:   runeKey("he"),
			check: func(t *testing.T, m Model, _ tea.Cmd) {
				if m.commandBarInput != "he" {
					t.Errorf("commandBarInput = %q", m.commandBarInput)
				}
			},
		},
		{
			name:  "backspace edits the command bar",
			setup: func(m *Model) { *m = openCommandBar(*m); m.commandBarInput = "ab" },
			key:   tea.KeyMsg{Type: tea.KeyBackspace},
			check: func(t *testing.T, m Model, _ tea.Cmd) {
				if m.commandBarInput != "a" {
					t.Errorf("commandBarInput = %q", m.commandBarInput)
				}
			},
		},
		{
			name: "up browses command bar history",
			setup: func(m *Model) {
				*m = openCommandBar(*m)
				m.commandBarHistory = []string{"old", "new"}
			},
			key: tea.KeyMsg{Type: tea.KeyUp},
			check: func(t *testing.T, m Model, _ tea.Cmd) {
				if m.commandBarInput != "new" {
					t.Errorf("commandBarInput = %q", m.commandBarInput)
				}
			},
		},
		{
			name: "down past newest clears command bar",
			setup: func(m *Model) {
				*m = openCommandBar(*m)
				m.commandBarHistory = []string{"old"}
				m.commandBarHistoryIdx = 0
				m.commandBarInput = "old"
			},
			key: tea.KeyMsg{Type: tea.KeyDown},
			check: func(t *testing.T, m Model, _ tea.Cmd) {
				if m.commandBarInput != "" || m.commandBarHistoryIdx != -1 {
					t.Errorf("commandBarInput=%q idx=%d", m.commandBarInput, m.commandBarHistoryIdx)
				}
			},
		},
		{
			name:  "esc closes the command bar",
			setup: func(m *Model) { *m = openCommandBar(*m) },
			key:   tea.KeyMsg{Type: tea.KeyEsc},
			check: func(t *testing.T, m Model, _ tea.Cmd) {
				if m.commandBarActive {
					t.Error("command bar still open")
				}
			},
		},
		{
			name:  "esc clears typed input",
			setup: func(m *Model) { m.setInput("draft") },
			key:   tea.KeyMsg{Type: tea.KeyEsc},
			check: func(t *testing.T, m Model, _ tea.Cmd) {
				if m.input != "" {
					t.Errorf("input = %q", m.input)
				}
			},
		},
		{
			name:  "ctrl+c clears typed input before quitting",
			setup: func(m *Model) { m.setInput("draft") },
			key:   tea.KeyMsg{Type: tea.KeyCtrlC},
			check: func(t *testing.T, m Model, cmd tea.Cmd) {
				if m.input != "" || cmd != nil {
					t.Errorf("input=%q cmd=%v", m.input, cmd != nil)
				}
			},
		},
		{
			name: "first ctrl+c on empty input arms quit",
			key:  tea.KeyMsg{Type: tea.KeyCtrlC},
			check: func(t *testing.T, m Model, cmd tea.Cmd) {
				if m.quitArmedAt.IsZero() {
					t.Error("quit not armed")
				}
				if cmd == nil {
					t.Error("expected a tick to clear the confirmation")
				}
				if got := ansi.Strip(m.renderHintRow()); !strings.Contains(got, "Press Ctrl+C again to exit") {
					t.Errorf("hint row = %q", got)
				}
			},
		},
		{
			name:  "second ctrl+c quits",
			setup: func(m *Model) { m.quitArmedAt = time.Now() },
			key:   tea.KeyMsg{Type: tea.KeyCtrlC},
			check: func(t *testing.T, m Model, cmd tea.Cmd) {
				if cmd == nil {
					t.Fatal("expected quit")
				}
				if _, ok := cmd().(tea.QuitMsg); !ok {
					t.Error("expected tea.QuitMsg")
				}
			},
		},
		{
			name:  "ctrl+c during turn cancels and discards queue",
			setup: func(m *Model) { m.turnActive = true; m.pendingQueue = []string{"a", "b"} },
			key:   tea.KeyMsg{Type: tea.KeyCtrlC},
			check: func(t *testing.T, m Model, cmd tea.Cmd) {
				if m.turnActive || m.pendingQueue != nil {
					t.Errorf("turnActive=%v queue=%v", m.turnActive, m.pendingQueue)
				}
				if got := scrollbackText(t, cmd); !strings.Contains(got, "(2 queued messages discarded)") {
					t.Errorf("scrollback = %q", got)
				}
			},
		},
		{
			name: "ctrl+d quits on empty idle input",
			key:  tea.KeyMsg{Type: tea.KeyCtrlD},
			check: func(t *testing.T, m Model, cmd tea.Cmd) {
				if cmd == nil {
					t.Fatal("expected quit")
				}
			},
		},
		{
			name: "enter starts the paste debounce",
			key:  tea.KeyMsg{Type: tea.KeyEnter},
			check: func(t *testing.T, m Model, cmd tea.Cmd) {
				if !m.enterPending || m.enterSeq != 1 || cmd == nil {
					t.Errorf("enterPending=%v seq=%d cmd=%v", m.enterPending, m.enterSeq, cmd != nil)
				}
			},
		},
		{
			name:  "key after pending enter becomes a newline",
			setup: func(m *Model) { m.enterPending = true },
			key:   tea.KeyMsg{Type: tea.KeyLeft},
			check: func(t *testing.T, m Model, _ tea.Cmd) {
				if m.enterPending || !strings.Contains(m.input, "\n") {
					t.Errorf("enterPending=%v input=%q", m.enterPending, m.input)
				}
			},
		},
		{
			name: "bracketed paste inserts runes",
			key:  tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("pasted"), Paste: true},
			check: func(t *testing.T, m Model, _ tea.Cmd) {
				if m.input != "pasted" {
					t.Errorf("input = %q", m.input)
				}
			},
		},
		{
			name: "typed runes are buffered",
			key:  runeKey("x"),
			check: func(t *testing.T, m Model, cmd tea.Cmd) {
				if string(m.inputBuf) != "x" || cmd == nil {
					t.Errorf("inputBuf=%q cmd=%v", m.inputBuf, cmd != nil)
				}
			},
		},
		{
			name:  "backspace edits the input",
			setup: func(m *Model) { m.setInput("ab") },
			key:   tea.KeyMsg{Type: tea.KeyBackspace},
			check: func(t *testing.T, m Model, _ tea.Cmd) {
				if m.input != "a" {
					t.Errorf("input = %q", m.input)
				}
			},
		},
		{
			name:  "ctrl+j inserts a newline",
			setup: func(m *Model) { m.setInput("a") },
			key:   tea.KeyMsg{Type: tea.KeyCtrlJ},
			check: func(t *testing.T, m Model, _ tea.Cmd) {
				if m.input != "a\n" {
					t.Errorf("input = %q", m.input)
				}
			},
		},
		{
			name: "up recalls input history",
			setup: func(m *Model) {
				m.history = []string{"earlier"}
			},
			key: tea.KeyMsg{Type: tea.KeyUp},
			check: func(t *testing.T, m Model, _ tea.Cmd) {
				if m.input != "earlier" {
					t.Errorf("input = %q", m.input)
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
			next, cmd := m.handleKey(tc.key)
			tc.check(t, next.(Model), cmd)
		})
	}
}
