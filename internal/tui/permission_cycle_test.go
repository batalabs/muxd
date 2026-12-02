// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"errors"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/batalabs/muxd/internal/permissions"
)

func TestNextPermissionMode(t *testing.T) {
	tests := []struct {
		name    string
		current string
		skip    bool
		want    string
	}{
		{"unset is ask, which goes to accept-edits", "", false, permissions.ModeAcceptEdits},
		{"accept-edits goes to full-auto", permissions.ModeAcceptEdits, false, permissions.ModeFullAuto},
		{"full-auto goes back to ask", permissions.ModeFullAuto, false, permissions.ModeAsk},
		{"accept-edits goes back to ask once full-auto was refused", permissions.ModeAcceptEdits, true, permissions.ModeAsk},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := nextPermissionMode(tt.current, tt.skip); got != tt.want {
				t.Fatalf("nextPermissionMode(%q, %v) = %q, want %q", tt.current, tt.skip, got, tt.want)
			}
		})
	}
}

func TestShiftTab_SwitchesPermissionMode(t *testing.T) {
	shiftTab := tea.KeyMsg{Type: tea.KeyShiftTab}

	t.Run("without a completion list it switches the mode quietly", func(t *testing.T) {
		m := newTestModel(t)
		next, cmd := m.handleKey(shiftTab)
		got := next.(Model)
		if got.Prefs.PermissionsMode != permissions.ModeAcceptEdits {
			t.Fatalf("mode = %q, want accept-edits", got.Prefs.PermissionsMode)
		}
		if text := scrollbackText(t, cmd); text != "" {
			t.Fatalf("printed %q; the footer shows the mode", text)
		}
	})

	t.Run("with a completion list it steps back through it instead", func(t *testing.T) {
		m := newTestModel(t)
		m.completionOn, m.completions, m.input = true, []string{"/help", "/model"}, "/"
		next, _ := m.handleKey(shiftTab)
		got := next.(Model)
		if got.Prefs.PermissionsMode != "" {
			t.Fatalf("mode changed to %q while completing", got.Prefs.PermissionsMode)
		}
		if got.completionIdx != 1 {
			t.Fatalf("completionIdx = %d, want 1", got.completionIdx)
		}
	})
}

func TestPermissionsApplied_Quiet(t *testing.T) {
	t.Run("a quiet success prints nothing", func(t *testing.T) {
		m := newTestModel(t)
		_, cmd := m.handlePermissionsApplied(permissionsAppliedMsg{mode: permissions.ModeAcceptEdits, quiet: true})
		if text := scrollbackText(t, cmd); text != "" {
			t.Fatalf("printed %q", text)
		}
	})
	t.Run("a refused full-auto is reported and skipped from then on", func(t *testing.T) {
		m := newTestModel(t)
		m.Prefs.PermissionsMode = permissions.ModeFullAuto
		next, cmd := m.handlePermissionsApplied(permissionsAppliedMsg{mode: permissions.ModeFullAuto, prevMode: permissions.ModeAcceptEdits,
			err: errors.New("HTTP 403: full-auto is for the Hub owner and admins"), session: true, quiet: true})
		got := next.(Model)
		if !got.fullAutoRefused || got.Prefs.PermissionsMode != permissions.ModeAcceptEdits {
			t.Fatalf("refused=%v mode=%q", got.fullAutoRefused, got.Prefs.PermissionsMode)
		}
		if text := scrollbackText(t, cmd); text == "" {
			t.Fatal("the refusal was not reported")
		}
	})
}
