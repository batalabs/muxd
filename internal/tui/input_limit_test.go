// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/batalabs/muxd/internal/daemon"
)

func TestModel_PasteIsCappedAtOneMiB(t *testing.T) {
	big := strings.Repeat("a", maxInputBytes+10)
	accented := strings.Repeat("é", maxInputBytes/2+5) // two bytes each, cut must not split one
	tests := []struct {
		name       string
		deliver    func(Model) (tea.Model, tea.Cmd)
		wantLen    int
		wantNotice bool
	}{
		{"clipboard paste within the cap", func(m Model) (tea.Model, tea.Cmd) {
			return m.Update(PasteMsg{Text: "hello"})
		}, 5, false},
		{"clipboard paste over the cap is cut", func(m Model) (tea.Model, tea.Cmd) {
			return m.Update(PasteMsg{Text: big})
		}, maxInputBytes, true},
		{"bracketed paste over the cap is cut", func(m Model) (tea.Model, tea.Cmd) {
			return m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(big), Paste: true})
		}, maxInputBytes, true},
		{"cut keeps whole characters", func(m Model) (tea.Model, tea.Cmd) {
			return m.Update(PasteMsg{Text: accented})
		}, maxInputBytes, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := newTestModel(t)
			next, cmd := tc.deliver(m)
			got := next.(Model)
			if len(got.input) != tc.wantLen {
				t.Errorf("input is %d bytes, want %d", len(got.input), tc.wantLen)
			}
			if !utf8.ValidString(got.input) {
				t.Error("cut split a character")
			}
			notice := scrollbackText(t, cmd)
			if hasNotice := strings.Contains(notice, "1 MiB"); hasNotice != tc.wantNotice {
				t.Errorf("notice %q, want notice %v", notice, tc.wantNotice)
			}
		})
	}
}

func TestModel_TypedInputStopsAtCapWithOneNotice(t *testing.T) {
	m := newTestModel(t)
	next, _ := m.Update(PasteMsg{Text: strings.Repeat("a", maxInputBytes)})
	m = next.(Model)
	var notices int
	for range 3 {
		next, cmd := m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("b")})
		m = next.(Model)
		if strings.Contains(scrollbackText(t, cmd), "1 MiB") {
			notices++
		}
	}
	m.flushInputBuf()
	if len(m.input) != maxInputBytes {
		t.Errorf("input is %d bytes, want %d", len(m.input), maxInputBytes)
	}
	if notices != 1 {
		t.Errorf("got %d notices, want exactly one", notices)
	}
}

func TestModel_SubmitTooLargeIsExplained(t *testing.T) {
	m := newTestModel(t)
	m.turnActive = true
	err := fmt.Errorf("%w: a message, including images, can be at most 20 MiB", daemon.ErrSubmitTooLarge)
	_, cmd := m.Update(StreamDoneMsg{Err: err})
	if got := scrollbackText(t, cmd); !strings.Contains(got, "20 MiB") {
		t.Errorf("transcript %q does not explain the limit", got)
	}
}
