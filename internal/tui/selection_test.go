// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

// selectionModel is a sized model whose transcript holds lines "line 0".."line n-1".
func selectionModel(t *testing.T, n int) Model {
	t.Helper()
	next, _ := newTestModel(t).Update(tea.WindowSizeMsg{Width: 60, Height: 16})
	m := next.(Model)
	m.chatViewport.Clear()
	var lines []string
	for i := range n {
		lines = append(lines, fmt.Sprintf("line %d", i))
	}
	m.chatViewport.Append(strings.Join(lines, "\n"))
	m.chatViewport.vp.GotoTop()
	m.chatViewport.userScrolled = true
	return m
}

func mouse(m Model, action tea.MouseAction, x, y int) (Model, tea.Cmd) {
	next, cmd, _ := m.handleSelectionMouse(tea.MouseMsg{X: x, Y: y, Action: action, Button: tea.MouseButtonLeft})
	return next, cmd
}

func TestSelection_DragCopiesText(t *testing.T) {
	m := selectionModel(t, 5)
	top := m.chatViewport.vp.YOffset
	m, _ = mouse(m, tea.MouseActionPress, 0, 1)
	m, _ = mouse(m, tea.MouseActionMotion, 40, 3)
	if got := m.selectedText(); !strings.Contains(got, "line "+fmt.Sprint(top+1)) || !strings.Contains(got, "line "+fmt.Sprint(top+3)) {
		t.Fatalf("selected %q", got)
	}
	m, cmd := mouse(m, tea.MouseActionRelease, 40, 3)
	if cmd == nil || !m.sel.shown || m.sel.note != "Copied 3 lines" {
		t.Fatalf("release: cmd=%v shown=%v note=%q", cmd != nil, m.sel.shown, m.sel.note)
	}
	if text := ansi.Strip(m.renderStatus()); !strings.Contains(text, "Copied 3 lines") {
		t.Fatalf("status = %q", text)
	}
}

func TestSelection_DragPastTheEdgeScrolls(t *testing.T) {
	m := selectionModel(t, 200)
	h := m.layout().viewportHeight
	m, _ = mouse(m, tea.MouseActionPress, 0, 0)
	for range 30 {
		m, _ = mouse(m, tea.MouseActionMotion, 10, h+5)
	}
	if m.chatViewport.vp.YOffset != 30 {
		t.Fatalf("YOffset = %d, want 30 after 30 moves at the bottom edge", m.chatViewport.vp.YOffset)
	}
	got := m.selectedText()
	if lines := strings.Count(got, "\n") + 1; lines < h+29 {
		t.Fatalf("selection spans %d lines, want more than one screen (%d)", lines, h)
	}
	if !strings.HasPrefix(got, "line 0") {
		t.Fatalf("selection starts %q", got[:min(len(got), 20)])
	}
}

func TestSelection_ClickIsNotASelection(t *testing.T) {
	m := selectionModel(t, 5)
	m, _ = mouse(m, tea.MouseActionPress, 3, 2)
	m, cmd := mouse(m, tea.MouseActionRelease, 3, 2)
	if cmd != nil || m.sel.shown || m.sel.dragging {
		t.Fatalf("a click selected: %+v", m.sel)
	}
}

func TestSelection_HighlightAndClear(t *testing.T) {
	m := selectionModel(t, 5)
	m, _ = mouse(m, tea.MouseActionPress, 0, 0)
	m, _ = mouse(m, tea.MouseActionMotion, 20, 1)
	m, _ = mouse(m, tea.MouseActionRelease, 20, 1)
	view := m.chatViewport.View()
	if highlighted := m.highlightSelection(view); highlighted == view || ansi.Strip(highlighted) != ansi.Strip(view) {
		t.Fatal("highlight must restyle the selected cells without changing the text")
	}
	next, _ := m.handleKey(tea.KeyMsg{Type: tea.KeyEsc})
	if got := next.(Model); got.sel.shown || got.sel.note != "" {
		t.Fatalf("Esc kept the selection: %+v", got.sel)
	}
}
