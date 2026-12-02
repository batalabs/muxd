// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// Bubble Tea v1 hides the terminal's own cursor in full-screen mode and has
// no way to place it, so the prompt draws a thin line cursor itself. It sits
// between characters (it takes one cell, like the terminal's bar cursor),
// so the text around it stays readable, and it blinks.
const (
	glyphCursor   = "▏"
	cursorBlinkOn = 530 * time.Millisecond
)

// cursorBlinkMsg flips the cursor's blink phase.
type cursorBlinkMsg struct{}

func cursorBlinkCmd() tea.Cmd {
	return tea.Tick(cursorBlinkOn, func(time.Time) tea.Msg { return cursorBlinkMsg{} })
}

// handleCursorBlink toggles the cursor and schedules the next blink. A
// single chain runs for the life of the program; keys reset the phase.
func (m Model) handleCursorBlink() (tea.Model, tea.Cmd) {
	m.cursorOff = !m.cursorOff
	return m, cursorBlinkCmd()
}

// cursorStyle draws the line cursor in bright foreground: near-white on dark
// terminals, near-black on light ones, like the terminal's own cursor.
var cursorStyle = lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Dark: "#F5F5F7", Light: "#1C1C1F"}).Bold(true)

// glyphCursorStart is the cursor drawn in the cell before column 2: a bar on
// the right edge of its cell, so it touches the first character.
const glyphCursorStart = "▕"

// startCursorGlyph is the cursor cell before the first character, or a
// space in the off phase.
func (m Model) startCursorGlyph() string {
	if m.cursorOff {
		return " "
	}
	return glyphCursorStart
}

// cursorGlyph is the cursor cell: the bar, or a space in the off phase so
// the text never shifts.
func (m Model) cursorGlyph() string {
	if m.cursorOff {
		return " "
	}
	return glyphCursor
}

// withLineCursor inserts the cursor marker at the rune position cursor.
func withLineCursor(input string, cursor int) string {
	r := []rune(input)
	cursor = max(0, min(cursor, len(r)))
	return string(r[:cursor]) + glyphCursor + string(r[cursor:])
}

// styleInputRow styles one wrapped row of the draft on the shaded
// background, drawing the cursor marker (if the row has it) in the accent.
func (m Model) styleInputRow(row string) string {
	text := shadeStyle(InputStyle)
	before, after, found := strings.Cut(row, glyphCursor)
	if !found {
		return text.Render(row)
	}
	return text.Render(before) + shadeStyle(cursorStyle).Render(m.cursorGlyph()) + text.Render(after)
}
