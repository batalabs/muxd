// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"fmt"
	"strings"

	"github.com/batalabs/muxd/internal/diff"
)

// bashPreviewLines is how many output lines a finished command shows.
const bashPreviewLines = 4

// splitToolDiff separates a tool's text output from a diff appended after
// diff.DiffSentinel.
func splitToolDiff(result string) (output, diffText string) {
	if idx := strings.Index(result, diff.DiffSentinel); idx != -1 {
		return result[:idx], result[idx+len(diff.DiffSentinel):]
	}
	return result, ""
}

// toolResultLines returns the unindented lines under a tool call: a summary
// line first, then any preview (command output, diff, checklist).
func toolResultLines(name, result string, isError bool, width int) []string {
	output, diffText := splitToolDiff(result)
	output = strings.TrimRight(strings.ReplaceAll(output, "\r", ""), "\n")
	if isError {
		return errorResultLines(output, width)
	}
	switch name {
	case "file_edit", "file_write", "patch_apply":
		return editResultLines(name, output, diffText, width)
	case "bash", "bash_output":
		return previewLines(output, "(No output)", width)
	case "todo_write", "todo_read":
		if items := parseTodosFromResult(output); len(items) > 0 {
			return renderTodoLines(items, width)
		}
	}
	return []string{mutedStyle.Render(ToolResultHeader(name, output))}
}

func errorResultLines(output string, width int) []string {
	lines := nonEmptyLines(output)
	if len(lines) == 0 {
		return []string{badStyle.Render("Error")}
	}
	if strings.HasPrefix(lines[0], "User denied permission") {
		return []string{dimStyle.Render("Declined. Tell muxd what to do instead.")}
	}
	out := []string{badStyle.Render(truncateRunes("Error: "+lines[0], width))}
	for i, l := range lines[1:] {
		if i == 2 {
			out = append(out, dimStyle.Render(fmt.Sprintf("%s +%d lines", glyphEllipsis, len(lines)-3)))
			break
		}
		out = append(out, dimStyle.Render(truncateRunes(l, width)))
	}
	return out
}

func editResultLines(name, output, diffText string, width int) []string {
	rows := parseUnifiedDiff(diffText)
	summary := firstLine(output)
	if diffText != "" {
		added, removed := diffStats(rows)
		verb := "Updated"
		if name == "file_write" {
			verb = "Wrote"
		}
		summary = fmt.Sprintf("%s with %s and %s", verb, plural(added, "addition"), plural(removed, "removal"))
	}
	out := []string{mutedStyle.Render(truncateRunes(summary, width))}
	if diffText != "" {
		out = append(out, renderDiffRows(rows, width)...)
	}
	return out
}

// previewLines shows the first few lines of output, dimmed, then "… +N lines".
func previewLines(output, empty string, width int) []string {
	return previewLinesN(output, empty, width, bashPreviewLines)
}

// previewLinesN is previewLines showing up to n lines.
func previewLinesN(output, empty string, width, n int) []string {
	lines := strings.Split(output, "\n")
	// Leading blank lines would leave the "⎿" line empty.
	for len(lines) > 0 && strings.TrimSpace(lines[0]) == "" {
		lines = lines[1:]
	}
	if len(lines) == 0 {
		return []string{dimStyle.Render(empty)}
	}
	n = min(len(lines), n)
	out := make([]string, 0, n+1)
	for _, l := range lines[:n] {
		out = append(out, dimStyle.Render(truncateRunes(strings.ReplaceAll(l, "\t", "    "), width)))
	}
	if extra := len(lines) - n; extra > 0 {
		out = append(out, dimStyle.Render(fmt.Sprintf("%s +%d lines", glyphEllipsis, extra)))
	}
	return out
}

// indentResult prefixes the first line with "  ⎿  " and the rest with
// matching padding.
func indentResult(lines []string) string {
	var b strings.Builder
	for i, l := range lines {
		if i > 0 {
			b.WriteString("\n" + resultPad)
		} else {
			b.WriteString(dimStyle.Render(resultIndent))
		}
		b.WriteString(l)
	}
	return b.String()
}

func nonEmptyLines(s string) []string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if strings.TrimSpace(l) != "" {
			out = append(out, strings.TrimRight(l, " \t\r"))
		}
	}
	return out
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}
