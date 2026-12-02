// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// menuMaxRows is how many completion rows show at once.
const menuMaxRows = 8

// menuWindow is the slice of completion items on screen, scrolled so the
// highlighted one is visible.
func (m Model) menuWindow() (items []string, sel, start, end int) {
	items, sel = m.menuItems()
	if sel >= menuMaxRows {
		start = sel - menuMaxRows + 1
	}
	return items, sel, start, min(len(items), start+menuMaxRows)
}

// menuTop is the screen row of the first completion row, or -1 when no
// menu is showing. It mirrors the order View and renderBottom draw in: the
// update banner, the transcript, a blank row, the live area and its blank
// row, then the bottom area, where the menu sits above the input.
func (m Model) menuTop() int {
	if !m.menuVisible() || m.commandBarActive {
		return -1
	}
	if _, ok := m.permission(); ok || m.mcpTrust != nil {
		return -1
	}
	l := m.layout()
	row := l.viewportHeight + 1
	if l.banner != "" {
		row++
	}
	if l.live != "" {
		row += lineCount(l.live) + 1
	}
	if m.pendingAsk && strings.TrimSpace(m.askPrompt) != "" {
		row += lineCount(renderQuestionBox(m.askPrompt, m.width))
	}
	return row
}

// menuItemAt is the index of the completion item drawn at screen row y, or -1.
func (m Model) menuItemAt(y int) int {
	top := m.menuTop()
	if top < 0 {
		return -1
	}
	_, _, start, end := m.menuWindow()
	if i := start + (y - top); y >= top && i < end {
		return i
	}
	return -1
}

// handleMenuMouse lets the completion menu be used with the mouse: a click
// accepts the item like Tab, the wheel moves the highlight. It reports
// whether the event was on the menu.
func (m Model) handleMenuMouse(msg tea.MouseMsg) (Model, bool) {
	idx := m.menuItemAt(msg.Y)
	if idx < 0 {
		return m, false
	}
	switch {
	case msg.Button == tea.MouseButtonWheelUp:
		m.moveMenu(-1)
	case msg.Button == tea.MouseButtonWheelDown:
		m.moveMenu(1)
	case msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonLeft:
		m.acceptMenuItem(idx)
	default:
		return m, false
	}
	return m, true
}

// moveMenu moves the highlight by delta.
func (m *Model) moveMenu(delta int) {
	if m.completionAt {
		if delta < 0 {
			m.handleCompletionUp()
		} else {
			m.handleCompletionDown()
		}
		return
	}
	m.moveSlashSelection(delta)
}

// acceptMenuItem puts item idx into the prompt, as Tab does for the
// highlighted one: a slash command with a trailing space, or an @-path.
func (m *Model) acceptMenuItem(idx int) {
	items, _ := m.menuItems()
	if idx < 0 || idx >= len(items) {
		return
	}
	if m.completionAt {
		m.completionIdx = idx
		m.acceptAtCompletion(items[idx])
		return
	}
	m.setInput(items[idx] + " ")
	m.dismissCompletions()
}
