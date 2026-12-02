// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/batalabs/muxd/internal/domain"
)

// TestModel_ReplaceAtReference_Multibyte checks @-completion when the
// draft has characters wider than one byte before the cursor.
func TestModel_ReplaceAtReference_Multibyte(t *testing.T) {
	tests := []struct {
		name       string
		input      string
		cursor     int // in runes
		want       string
		wantCursor int
	}{
		{"accent before the token", "héllo @ma", 9, "héllo @main.go ", 15},
		{"emoji before the token, text after", "🙂 @ma tail", 5, "🙂 @main.go  tail", 11},
		{"ascii only", "see @ma", 7, "see @main.go ", 13},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := Model{input: tc.input, inputCursor: tc.cursor}
			m.replaceAtReference("@main.go")
			if m.input != tc.want || m.inputCursor != tc.wantCursor {
				t.Errorf("got %q cursor %d, want %q cursor %d", m.input, m.inputCursor, tc.want, tc.wantCursor)
			}
		})
	}
}

// TestModel_Enter_QueuesDuringTurn checks that Enter during a running turn
// queues the draft, as the hint row and placeholder promise.
func TestModel_Enter_QueuesDuringTurn(t *testing.T) {
	tests := []struct {
		name      string
		input     string
		wantQueue []string
		wantInput string
	}{
		{"message is queued", "and add tests", []string{"and add tests"}, ""},
		{"empty prompt queues nothing", "  ", nil, ""},
		{"slash commands wait for the turn", "/new", nil, "/new"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := newTestModel(t)
			m.Session = &domain.Session{ID: "s1"}
			m.turnActive = true
			m.setInput(tc.input)
			next, cmd := m.handleKey(tea.KeyMsg{Type: tea.KeyEnter})
			m = next.(Model)
			if cmd != nil {
				next, _ = m.Update(runTick(t, cmd))
				m = next.(Model)
			}
			if len(m.pendingQueue) != len(tc.wantQueue) || (len(tc.wantQueue) > 0 && m.pendingQueue[0] != tc.wantQueue[0]) {
				t.Errorf("queue = %q, want %q", m.pendingQueue, tc.wantQueue)
			}
			if m.input != tc.wantInput {
				t.Errorf("input = %q, want %q", m.input, tc.wantInput)
			}
		})
	}
}

// TestModel_Paste_StripsControlSequences checks pasted text cannot carry
// escape sequences into the draft.
func TestModel_Paste_StripsControlSequences(t *testing.T) {
	tests := []struct {
		name string
		msg  tea.Msg
	}{
		{"clipboard paste", PasteMsg{Text: "a\x1b]52;c;Zm9v\x07b\x1b[2Jc"}},
		{"bracketed paste", tea.KeyMsg{Type: tea.KeyRunes, Paste: true, Runes: []rune("a\x1b]52;c;Zm9v\x07b\x1b[2Jc")}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			next, _ := newTestModel(t).Update(tc.msg)
			if got := next.(Model).input; got != "abc" {
				t.Errorf("input = %q, want %q", got, "abc")
			}
		})
	}
}
