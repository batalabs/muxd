// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// ParseTableRow splits a pipe-delimited table row into trimmed cell strings.
func ParseTableRow(line string) []string {
	line = strings.TrimSpace(line)
	// Strip leading and trailing pipes.
	line = strings.TrimPrefix(line, "|")
	line = strings.TrimSuffix(line, "|")
	parts := strings.Split(line, "|")
	cells := make([]string, len(parts))
	for i, p := range parts {
		cells[i] = strings.TrimSpace(p)
	}
	return cells
}

// RenderTable renders a markdown table with box-drawing characters.
func RenderTable(headers []string, rows [][]string, width int) []string {
	numCols := len(headers)
	if numCols == 0 {
		return nil
	}

	const cellPad = 2 // one space each side of cell content

	// Calculate max content width for each column.
	colWidths := make([]int, numCols)
	for i, h := range headers {
		if w := stripMarkdownWidth(h); w > colWidths[i] {
			colWidths[i] = w
		}
	}
	for _, row := range rows {
		for i := 0; i < numCols && i < len(row); i++ {
			if w := stripMarkdownWidth(row[i]); w > colWidths[i] {
				colWidths[i] = w
			}
		}
	}

	// Fixed overhead: numCols+1 border chars + cellPad per column.
	fixedOverhead := numCols + 1 + numCols*cellPad
	available := width - fixedOverhead
	if available < numCols {
		available = numCols
	}

	// If total content width exceeds available, shrink proportionally.
	totalContent := 0
	for _, w := range colWidths {
		totalContent += w
	}
	if totalContent > available {
		for i := range colWidths {
			colWidths[i] = max(1, colWidths[i]*available/totalContent)
		}
	}

	// Build border lines.
	borderTop := buildBorder("\u250c", "\u252c", "\u2510", "\u2500", colWidths, cellPad)
	borderMid := buildBorder("\u251c", "\u253c", "\u2524", "\u2500", colWidths, cellPad)
	borderBot := buildBorder("\u2514", "\u2534", "\u2518", "\u2500", colWidths, cellPad)

	out := make([]string, 0, len(rows)+4)
	out = append(out, TableBorderStyle.Render(borderTop))

	// Header row.
	out = append(out, renderTableRow(headers, colWidths, cellPad, true))

	out = append(out, TableBorderStyle.Render(borderMid))

	// Data rows.
	for _, row := range rows {
		// Pad row to match column count.
		padded := make([]string, numCols)
		copy(padded, row)
		out = append(out, renderTableRow(padded, colWidths, cellPad, false))
	}

	out = append(out, TableBorderStyle.Render(borderBot))
	return out
}

// stripMarkdownWidth returns the visual width of text after stripping
// common inline markdown markers.
func stripMarkdownWidth(s string) int {
	s = inlineCodeRe.ReplaceAllString(s, "$1")
	s = boldRe.ReplaceAllString(s, "$1")
	s = strikethroughRe.ReplaceAllString(s, "$1")
	s = linkRe.ReplaceAllString(s, "$1 ($2)")
	return lipgloss.Width(s)
}

// buildBorder constructs a table border line using box-drawing characters.
func buildBorder(left, mid, right, horiz string, colWidths []int, cellPad int) string {
	var b strings.Builder
	b.WriteString(left)
	for i, w := range colWidths {
		b.WriteString(strings.Repeat(horiz, w+cellPad))
		if i < len(colWidths)-1 {
			b.WriteString(mid)
		}
	}
	b.WriteString(right)
	return b.String()
}

// renderTableRow renders a single row of a table.
func renderTableRow(cells []string, colWidths []int, cellPad int, isHeader bool) string {
	var b strings.Builder
	b.WriteString(TableBorderStyle.Render("\u2502"))
	for i, w := range colWidths {
		cell := ""
		if i < len(cells) {
			cell = cells[i]
		}

		// Format the cell first, then measure and pad based on styled width.
		var styled string
		if isHeader {
			// Strip bold markers from headers since the style already applies bold.
			clean := boldRe.ReplaceAllString(cell, "$1")
			styled = TableHeaderStyle.Render(clean)
		} else {
			styled = ApplyInlineFormatting(cell)
		}

		styledWidth := lipgloss.Width(styled)

		// Truncate if styled content exceeds column width.
		if styledWidth > w {
			// Re-format from a truncated raw cell.
			raw := boldRe.ReplaceAllString(cell, "$1")
			raw = inlineCodeRe.ReplaceAllString(raw, "$1")
			raw = strikethroughRe.ReplaceAllString(raw, "$1")
			raw = linkRe.ReplaceAllString(raw, "$1 ($2)")
			raw = TruncateToWidth(raw, w)
			if isHeader {
				styled = TableHeaderStyle.Render(raw)
			} else {
				styled = raw
			}
			styledWidth = lipgloss.Width(styled)
		}

		padRight := w - styledWidth
		if padRight < 0 {
			padRight = 0
		}
		b.WriteString(" " + styled + strings.Repeat(" ", padRight) + " ")
		if i < len(colWidths)-1 {
			b.WriteString(TableBorderStyle.Render("\u2502"))
		}
	}
	b.WriteString(TableBorderStyle.Render("\u2502"))
	return b.String()
}
