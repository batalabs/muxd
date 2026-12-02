// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"

	"github.com/batalabs/muxd/internal/domain"
)

// rowOf is the index of the first plain line containing needle, or -1.
func rowOf(out, needle string) int {
	for i, l := range strings.Split(ansi.Strip(out), "\n") {
		if strings.Contains(l, needle) {
			return i
		}
	}
	return -1
}

func TestRenderInput_PopupsAreSpacedFromThePrompt(t *testing.T) {
	tests := []struct {
		name   string
		model  Model
		needle string
		above  bool
	}{
		{"slash menu opens above with a gap", Model{width: 80, input: "/he", inputCursor: 3}, "/help", true},
		{"shortcuts sit below with a gap", Model{width: 80, showShortcuts: true}, "Ctrl+R", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			out := tc.model.renderInput()
			lines := strings.Split(ansi.Strip(out), "\n")
			prompt := rowOf(out, glyphChevron)
			item := rowOf(out, tc.needle)
			if prompt < 0 || item < 0 {
				t.Fatalf("prompt=%d item=%d in:\n%s", prompt, item, ansi.Strip(out))
			}
			if (item < prompt) != tc.above {
				t.Errorf("item row %d, prompt row %d, want above=%v", item, prompt, tc.above)
			}
			// The prompt block has a shaded blank row at each edge; between that
			// and the popup there must be one more plain blank row.
			edge := prompt + 2
			if tc.above {
				edge = prompt - 2
			}
			if strings.TrimSpace(lines[edge]) != "" {
				t.Errorf("no blank row between popup and prompt:\n%s", ansi.Strip(out))
			}
		})
	}
}

func TestEmptyPrompt_CursorTouchesPlaceholder(t *testing.T) {
	eachProfile(t, func(t *testing.T) {
		for _, m := range []Model{{width: 80}, {width: 80, history: []string{"x"}, suggestion: "Run the tests"}} {
			row := strings.Split(ansi.Strip(m.renderInputBox()), "\n")[1]
			want := glyphChevron + glyphCursorStart
			if !strings.HasPrefix(row, want) {
				t.Errorf("row = %q, want it to start with %q", row, want)
			}
			text := strings.TrimPrefix(row, want)
			if strings.HasPrefix(text, " ") {
				t.Errorf("gap between the cursor and the text: %q", row)
			}
		}
	})
}

func TestCursor_IsBrightNotAccent(t *testing.T) {
	old := lipgloss.ColorProfile()
	t.Cleanup(func() { lipgloss.SetColorProfile(old) })
	lipgloss.SetColorProfile(termenv.TrueColor)
	lipgloss.SetHasDarkBackground(true)
	got := cursorStyle.Render(glyphCursor)
	if strings.Contains(got, "176;138;224") || !strings.Contains(got, "245;245;247") {
		t.Errorf("cursor should be bright white on dark terminals, got %q", got)
	}
}

func TestCursor_AtStartOfTypedText(t *testing.T) {
	m := Model{width: 60, input: "hello", inputCursor: 0}
	row := strings.Split(ansi.Strip(m.renderInputBox()), "\n")[1]
	if !strings.HasPrefix(row, glyphChevron+glyphCursorStart+"hello") {
		t.Errorf("row = %q", row)
	}
	m.inputCursor = 5
	row = strings.Split(ansi.Strip(m.renderInputBox()), "\n")[1]
	if !strings.HasPrefix(row, glyphChevron+" hello"+glyphCursor) {
		t.Errorf("row = %q", row)
	}
}

// menuModel is a sized model with the slash menu open.
func menuModel() Model {
	m := Model{width: 80, height: 30, input: "/re", inputCursor: 3, Session: &domain.Session{ID: "s"}}
	m.chatViewport.Init(80, 10)
	return m.syncViewport()
}

func TestMenu_MouseSelects(t *testing.T) {
	m := menuModel()
	items := m.liveSlashSuggestions()
	top := m.menuTop()
	if top < 0 {
		t.Fatal("menu not showing")
	}
	view := strings.Split(ansi.Strip(m.View()), "\n")
	if !strings.Contains(view[top], items[0]) || !strings.Contains(view[top+1], items[1]) {
		t.Fatalf("menuTop %d does not match the screen:\n%s", top, strings.Join(view, "\n"))
	}
	t.Run("click accepts the item", func(t *testing.T) {
		next, _ := m.handleMouse(tea.MouseMsg{X: 4, Y: top + 1, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
		if got := next.(Model).input; got != items[1]+" " {
			t.Errorf("input = %q, want %q", got, items[1]+" ")
		}
	})
	t.Run("wheel moves the highlight", func(t *testing.T) {
		next, _ := m.handleMouse(tea.MouseMsg{X: 4, Y: top, Button: tea.MouseButtonWheelDown})
		nm := next.(Model)
		if _, sel := nm.menuItems(); sel != 1 {
			t.Errorf("highlight = %d, want 1", sel)
		}
	})
	t.Run("clicks off the menu are ignored", func(t *testing.T) {
		next, _ := m.handleMouse(tea.MouseMsg{X: 4, Y: 0, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
		if next.(Model).input != "/re" {
			t.Error("click outside the menu changed the prompt")
		}
	})
}

func TestMenu_AtFilesClickable(t *testing.T) {
	inDir(t, map[string]string{"main.go": "x", "makefile": "y"})
	m := typeText(t, Model{width: 80, height: 30, Session: &domain.Session{ID: "s"}}, "see @ma")
	m.chatViewport.Init(80, 10)
	m = m.syncViewport()
	top := m.menuTop()
	next, _ := m.handleMouse(tea.MouseMsg{X: 4, Y: top + 1, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	if got := next.(Model).input; got != "see @makefile " {
		t.Errorf("input = %q", got)
	}
}

func TestShortcuts_EveryKeyHasAShortLabel(t *testing.T) {
	for _, k := range keyBindings {
		if _, ok := shortcutLabels[k.Keys]; !ok {
			t.Errorf("%s has no short label, so the shortcuts panel falls back to one wide column", k.Keys)
		}
	}
	if lines := strings.Count(Model{width: 110}.renderShortcuts(110), "\n") + 1; lines > 10 {
		t.Errorf("shortcuts panel is %d rows at 110 columns", lines)
	}
}
