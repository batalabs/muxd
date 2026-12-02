// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/batalabs/muxd/internal/domain"
)

func TestRenderHelp(t *testing.T) {
	tests := []struct {
		name  string
		topic string
		ok    bool
		want  []string
	}{
		{"overview lists groups and main keys", "", true, []string{"muxd help", "Sessions", "/new", "Keys", "Ctrl+J", "/help keys"}},
		{"keys topic lists every shortcut", "keys", true, []string{"Keyboard shortcuts", "Ctrl+D", "F3"}},
		{"command topic shows usage and details", "schedule", true, []string{"/schedule [list", "--daily"}},
		{"leading slash is accepted", "/branch", true, []string{"/branch [--at <n>]"}},
		{"alias resolves to its command", "nodes", true, []string{"/workers", "Also: /nodes"}},
		{"unknown topic is reported", "frobnicate", false, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			text, ok := renderHelp(tt.topic)
			if ok != tt.ok {
				t.Fatalf("renderHelp(%q) ok = %v, want %v", tt.topic, ok, tt.ok)
			}
			for _, want := range tt.want {
				if !strings.Contains(text, want) {
					t.Errorf("renderHelp(%q) is missing %q", tt.topic, want)
				}
			}
		})
	}
}

// Every command the help lists must reach a real handler. Unknown commands fall
// through to submitToAgent, so the switch in commands.go must name each one.
func TestHelpListsOnlyHandledCommands(t *testing.T) {
	source, err := os.ReadFile("commands.go")
	if err != nil {
		t.Fatal(err)
	}
	handled := map[string]bool{}
	for _, match := range regexp.MustCompile(`"(/[a-z-]+)"`).FindAllStringSubmatch(string(source), -1) {
		handled[match[1]] = true
	}
	for _, c := range domain.CommandDefs {
		for _, name := range append([]string{c.Name}, c.Aliases...) {
			if !handled[name] {
				t.Errorf("help lists %s but commands.go does not handle it", name)
			}
		}
	}
}

func TestModel_HandleKey_QuitKeys(t *testing.T) {
	quits := func(cmd tea.Cmd) bool {
		for _, msg := range runCmds(t, cmd) {
			if _, ok := msg.(tea.QuitMsg); ok {
				return true
			}
		}
		return false
	}
	t.Run("one ctrl+c on an empty prompt asks before quitting", func(t *testing.T) {
		m := Model{}
		// The first press returns only a redraw tick for when the
		// confirmation expires; running it would wait out the window.
		next, _ := m.handleKey(tea.KeyMsg{Type: tea.KeyCtrlC})
		if !next.(Model).quitArmed(time.Now()) {
			t.Fatal("first Ctrl+C did not arm quitting")
		}
		_, cmd := next.(Model).handleKey(tea.KeyMsg{Type: tea.KeyCtrlC})
		if !quits(cmd) {
			t.Fatal("second Ctrl+C did not quit")
		}
	})
	t.Run("a late second ctrl+c asks again", func(t *testing.T) {
		m := Model{quitArmedAt: time.Now().Add(-quitConfirmWindow - time.Second)}
		next, _ := m.handleKey(tea.KeyMsg{Type: tea.KeyCtrlC})
		// Re-arming means it asked again instead of quitting.
		if !next.(Model).quitArmed(time.Now()) {
			t.Fatal("Ctrl+C after the window did not ask again")
		}
	})
	t.Run("ctrl+c clears typed text first", func(t *testing.T) {
		m := Model{}
		m.setInput("half a thought")
		next, cmd := m.handleKey(tea.KeyMsg{Type: tea.KeyCtrlC})
		if quits(cmd) || next.(Model).input != "" {
			t.Fatalf("Ctrl+C with text: quit=%v input=%q", quits(cmd), next.(Model).input)
		}
	})
	t.Run("ctrl+d quits on an empty prompt", func(t *testing.T) {
		_, cmd := Model{}.handleKey(tea.KeyMsg{Type: tea.KeyCtrlD})
		if !quits(cmd) {
			t.Fatal("Ctrl+D did not quit")
		}
	})
	t.Run("ctrl+d does nothing while typing", func(t *testing.T) {
		m := Model{}
		m.setInput("draft")
		_, cmd := m.handleKey(tea.KeyMsg{Type: tea.KeyCtrlD})
		if quits(cmd) {
			t.Fatal("Ctrl+D quit with text in the prompt")
		}
	})
}
