// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/batalabs/muxd/internal/provider"
)

// TestWorkerWritesCmd_ReportsFailuresInTranscript checks that a failed
// write is reported in the transcript, not written to stderr under the
// full-screen view.
func TestWorkerWritesCmd_ReportsFailuresInTranscript(t *testing.T) {
	ok := workerWrite{label: "save title", run: func() error { return nil }}
	bad := workerWrite{label: "set config", run: func() error { return errors.New("worker down") }}
	tests := []struct {
		name   string
		writes []workerWrite
		want   string
	}{
		{"all succeed", []workerWrite{ok, ok}, ""},
		{"one fails", []workerWrite{ok, bad}, "set config: worker down"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			msg := workerWritesCmd(tc.writes...)()
			if tc.want == "" {
				if msg != nil {
					t.Errorf("got %#v, want nothing", msg)
				}
				return
			}
			v, isView := msg.(AppendViewMsg)
			if !isView || !strings.Contains(ansi.Strip(v.Text), tc.want) {
				t.Errorf("got %#v, want a transcript line with %q", msg, tc.want)
			}
		})
	}
}

// TestModel_CopyMode_UsesProgramMouseCommands checks that copy mode turns
// mouse tracking off and on through Bubble Tea, not by writing to stdout
// from a command goroutine while the renderer runs.
func TestModel_CopyMode_UsesProgramMouseCommands(t *testing.T) {
	m := newTestModel(t)
	next, cmd := m.handleKey(tea.KeyMsg{Type: tea.KeyCtrlS})
	if got := fmt.Sprintf("%T", cmd()); got != fmt.Sprintf("%T", tea.DisableMouse()) {
		t.Errorf("entering copy mode sent %s", got)
	}
	_, cmd = next.(Model).handleKey(tea.KeyMsg{Type: tea.KeyEsc})
	if got := fmt.Sprintf("%T", cmd()); got != fmt.Sprintf("%T", tea.EnableMouseCellMotion()) {
		t.Errorf("leaving copy mode sent %s", got)
	}
}

// TestProviderErrorDetail_TruncatesOnRuneBoundary checks a long provider
// message is shortened without splitting a character.
func TestProviderErrorDetail_TruncatesOnRuneBoundary(t *testing.T) {
	pe := &provider.ProviderError{Provider: "zai", Raw: strings.Repeat("a", 199) + "漢字のエラー"}
	if got := providerErrorDetail(pe); !utf8.ValidString(got) {
		t.Errorf("detail is not valid UTF-8: %q", got)
	}
}
