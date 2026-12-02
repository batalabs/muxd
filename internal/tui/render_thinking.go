// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// thinkingPreviewLines is how many lines of each reasoning chunk are shown;
// the rest collapse into "… +N lines" so reasoning never floods the view.
const thinkingPreviewLines = 3

// renderThinking draws a chunk of model reasoning dim and italic under a
// "✻ Thinking…" label (only on the first chunk of a turn), collapsed to a
// short preview.
func renderThinking(text string, width int, first bool) string {
	wrapped := WrapWords(oneLine(text), max(16, width-2))
	var lines []string
	if first {
		lines = append(lines, ThinkingStyle.Render(glyphMark+" Thinking"+glyphEllipsis))
	}
	n := min(len(wrapped), thinkingPreviewLines)
	for _, l := range wrapped[:n] {
		lines = append(lines, "  "+ThinkingStyle.Render(l))
	}
	if extra := len(wrapped) - n; extra > 0 {
		lines = append(lines, "  "+dimStyle.Render(fmt.Sprintf("%s +%d lines", glyphEllipsis, extra)))
	}
	return strings.Join(lines, "\n")
}

// renderUserEcho draws a sent message as a full-width shaded block, like
// the prompt it was typed in: "›" before the first line, continuation lines
// aligned under the text, and a shaded blank row above and below.
func renderUserEcho(text string, width int) string {
	width = max(width, 20)
	var lines []string
	for _, para := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		lines = append(lines, WrapWords(para, max(16, width-4))...)
	}
	rows := []string{shadeRow("", width)}
	plain := shadeStyle(lipgloss.NewStyle())
	for i, l := range lines {
		lead := plain.Render("  ")
		if i == 0 {
			lead = shadeStyle(userEchoMark).Render(glyphChevron) + plain.Render(" ")
		}
		rows = append(rows, shadeRow(lead+shadeStyle(userEchoText).Render(l), width))
	}
	rows = append(rows, shadeRow("", width))
	return strings.Join(rows, "\n")
}
