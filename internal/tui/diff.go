// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// maxDiffRows is how many diff rows a tool result shows before collapsing.
const maxDiffRows = 20

var hunkHeaderRe = regexp.MustCompile(`^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@`)

// diffRow is one parsed line of a unified diff.
type diffRow struct {
	op   byte // '+', '-', ' ', '~' for a gap between hunks, '!' for a notice
	num  int
	text string
}

// parseUnifiedDiff turns a unified diff into numbered rows. File headers
// are dropped; a gap row separates hunks.
func parseUnifiedDiff(d string) []diffRow {
	var rows []diffRow
	oldLn, newLn := 0, 0
	inHunk := false
	// Files with CRLF endings would leave a "\r" that sends the terminal
	// cursor back to column 0 and blanks the row.
	for _, line := range strings.Split(strings.TrimRight(strings.ReplaceAll(d, "\r", ""), "\n"), "\n") {
		switch {
		// Inside a hunk, "--- x" is the removed line "-- x", not a header.
		case !inHunk && (strings.HasPrefix(line, "---") || strings.HasPrefix(line, "+++")):
			continue
		case strings.HasPrefix(line, "@@"):
			inHunk = true
			if m := hunkHeaderRe.FindStringSubmatch(line); m != nil {
				oldLn, _ = strconv.Atoi(m[1])
				newLn, _ = strconv.Atoi(m[2])
			}
			if len(rows) > 0 {
				rows = append(rows, diffRow{op: '~'})
			}
		// The diff writer's own "... N more lines (diff truncated)" notice
		// is not a file line, so it gets no number.
		case strings.HasPrefix(line, "... ") && strings.HasSuffix(line, "(diff truncated)"):
			rows = append(rows, diffRow{op: '!', text: line})
		case strings.HasPrefix(line, "-"):
			rows = append(rows, diffRow{op: '-', num: oldLn, text: line[1:]})
			oldLn++
		case strings.HasPrefix(line, "+"):
			rows = append(rows, diffRow{op: '+', num: newLn, text: line[1:]})
			newLn++
		default:
			rows = append(rows, diffRow{op: ' ', num: newLn, text: strings.TrimPrefix(line, " ")})
			oldLn++
			newLn++
		}
	}
	return rows
}

// diffStats counts added and removed lines.
func diffStats(rows []diffRow) (added, removed int) {
	for _, r := range rows {
		switch r.op {
		case '+':
			added++
		case '-':
			removed++
		}
	}
	return added, removed
}

// renderDiffRows draws a compact diff: line numbers, then tinted +/- lines
// filled to width, collapsed after maxDiffRows with "… +N lines".
func renderDiffRows(rows []diffRow, width int) []string {
	return renderDiffRowsLimit(rows, width, maxDiffRows)
}

// renderDiffRowsLimit is renderDiffRows with a custom row limit.
func renderDiffRowsLimit(rows []diffRow, width, limit int) []string {
	numW := 3
	for _, r := range rows {
		numW = max(numW, len(strconv.Itoa(r.num)))
	}
	textW := max(10, width-numW-3)
	shown := rows
	if len(rows) > limit {
		shown = rows[:limit]
	}
	out := make([]string, 0, len(shown)+1)
	for _, r := range shown {
		out = append(out, renderDiffRow(r, numW, textW))
	}
	if extra := len(rows) - len(shown); extra > 0 {
		out = append(out, dimStyle.Render(fmt.Sprintf("%s +%d lines", glyphEllipsis, extra)))
	}
	return out
}

func renderDiffRow(r diffRow, numW, textW int) string {
	switch r.op {
	case '~':
		return dimStyle.Render(strings.Repeat(" ", numW) + "  ⋮")
	case '!':
		return dimStyle.Render(strings.Repeat(" ", numW) + "   " + TruncateToWidth(r.text, textW))
	}
	num := dimStyle.Render(fmt.Sprintf("%*d", numW, r.num))
	text := strings.ReplaceAll(r.text, "\t", "    ")
	text = TruncateToWidth(text, textW)
	if pad := textW - lipgloss.Width(text); pad > 0 {
		text += strings.Repeat(" ", pad)
	}
	switch r.op {
	case '+':
		return num + " " + diffAddSign.Render("+ ") + diffAddLine.Render(text)
	case '-':
		return num + " " + diffDelSign.Render("- ") + diffDelLine.Render(text)
	}
	return num + "   " + diffCtxLine.Render(strings.TrimRight(text, " "))
}
