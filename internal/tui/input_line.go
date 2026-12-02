// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// maxInputRows caps how tall the input grows; longer drafts show their
// last rows.
const maxInputRows = 12

// starterHint is the dim text in the empty prompt before the first message.
const starterHint = "Describe a task, or type / for commands"

// renderInput returns the input area: the completion list above the shaded
// prompt, and under it the status lines or the shortcuts panel. When the
// command bar is active it renders the command bar instead.
func (m Model) renderInput() string {
	if m.commandBarActive {
		return m.renderCommandBar(m.width)
	}
	var parts []string
	// The completion menu opens above the prompt, where the transcript
	// leaves room, with a blank row between them; see menuTop.
	if m.menuVisible() {
		parts = append(parts, m.renderCompletionList(m.width), "")
	}
	parts = append(parts, m.renderInputBox())
	if m.showShortcuts {
		parts = append(parts, "", m.renderShortcuts(m.width))
	} else {
		parts = append(parts, m.renderHintRow())
	}
	return strings.Join(parts, "\n")
}

// renderInputBox draws the borderless prompt: a full-width shaded block
// with a blank row above and below, "›" in front of the first line, and the
// draft wrapped to the width. Empty, it shows the suggested follow-up as
// ghost text, or a neutral starter hint before the first message.
func (m Model) renderInputBox() string {
	width := max(m.width, 24)
	textW := max(8, width-4)
	var rows []string
	atStart := m.inputCursor <= 0
	switch {
	case m.input == "":
		rows = []string{m.emptyPromptRow(textW)}
	case atStart:
		for _, line := range strings.Split(m.input, "\n") {
			for _, wl := range hardWrapLine(line, textW) {
				rows = append(rows, m.styleInputRow(wl))
			}
		}
	default:
		for _, line := range strings.Split(withLineCursor(m.input, m.inputCursor), "\n") {
			for _, wl := range hardWrapLine(line, textW) {
				rows = append(rows, m.styleInputRow(wl))
			}
		}
	}
	if len(rows) > maxInputRows {
		rows = rows[len(rows)-maxInputRows:]
	}
	mark := shadeStyle(accentBoldStyle).Render(glyphChevron)
	if m.pendingAsk {
		mark = shadeStyle(warnStyle.Bold(true)).Render(glyphChevron)
	}
	// With the cursor at the start (and on the empty prompt) it sits in the
	// gutter cell right before column 2, touching the first character, so
	// text never moves when typing begins.
	gap := shadeStyle(lipgloss.NewStyle()).Render(" ")
	if atStart || m.input == "" {
		gap = shadeStyle(cursorStyle).Render(m.startCursorGlyph())
	}
	out := []string{shadeRow("", width)}
	for i, r := range rows {
		lead := shadeStyle(lipgloss.NewStyle()).Render("  ")
		if i == 0 {
			lead = mark + gap
		}
		out = append(out, shadeRow(lead+r, width))
	}
	out = append(out, shadeRow("", width))
	return strings.Join(out, "\n")
}

// emptyPromptRow is the ghost text of an empty prompt, starting in column
// 2 right after the cursor.
func (m Model) emptyPromptRow(width int) string {
	ghost, tip := m.placeholder(), ""
	if m.suggestionVisible() {
		ghost, tip = m.suggestion, "  tab to accept"
	}
	if ghost == "" {
		return ""
	}
	room := width - ansi.StringWidth(tip)
	if room < 12 {
		tip, room = "", width
	}
	return shadeStyle(ghostStyle).Render(truncateRunes(ghost, room)) + shadeStyle(mutedStyle).Render(tip)
}

// placeholder is the dim text in the empty prompt when there is no
// suggestion: a starter hint before the first message, otherwise only
// context-specific text.
func (m Model) placeholder() string {
	switch {
	case m.pendingAsk:
		return "Type your answer…"
	case m.turnActive:
		return "Type to queue a follow-up…"
	case len(m.history) == 0:
		return starterHint
	}
	return ""
}

// shadeRow pads a styled row with shaded spaces to the full width.
func shadeRow(s string, width int) string {
	if pad := width - ansi.StringWidth(s); pad > 0 {
		s += shadeStyle(lipgloss.NewStyle()).Render(strings.Repeat(" ", pad))
	}
	return s
}

// attachmentsHint names pending attachments for the hint row.
func (m Model) attachmentsHint() string {
	n := len(m.pendingAttachments)
	if n == 0 {
		return ""
	}
	label := "file"
	if n > 1 {
		label = "files"
	}
	return fmt.Sprintf("%d %s attached · /attach list", n, label)
}

// joinLeftRight places left and right on one line of width, two spaces in
// from each edge.
func joinLeftRight(left, right string, width int) string {
	gap := width - 4 - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 1 {
		return "  " + left
	}
	return "  " + left + strings.Repeat(" ", gap) + right
}
