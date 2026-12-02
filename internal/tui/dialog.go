// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// maxPreviewRows caps the command or edit preview inside a dialog.
const maxPreviewRows = 8

// renderPermissionDialog draws the approval box: the action as its title,
// a preview of the command or edit, and the numbered choices.
func renderPermissionDialog(req permRequest, selected, width int) string {
	width = max(width, 30)
	inner := width - 4
	lines := []string{accentBoldStyle.Render(req.title()), ""}
	lines = append(lines, permPreview(req, inner)...)
	lines = append(lines, "", textStyle.Render("Do you want to proceed?"))
	for i, c := range req.choices() {
		lines = append(lines, choiceLine(i, truncateRunes(c.label, inner-6), i == selected))
	}
	box := roundedBox(colAccentStrong).Width(width - 2).Render(strings.Join(lines, "\n"))
	hint := "  ↑↓ or 1-" + strconv.Itoa(len(req.choices())) + " to choose · enter to confirm · esc for no"
	if ansi.StringWidth(hint) > width {
		hint = "  ↑↓ choose · enter · esc for no"
	}
	hint = dimStyle.Render(hint)
	return box + "\n" + TruncateToWidth(hint, width)
}

// permPreview shows what the tool will do: the command, or the file and
// the text being replaced.
func permPreview(req permRequest, width int) []string {
	var out []string
	switch req.tool {
	case "bash", "bash_background":
		for _, l := range clampRows(wrapPlain(req.field("command"), width-4)) {
			out = append(out, "  "+textStyle.Render(l))
		}
	case "file_write", "file_edit", "patch_apply":
		out = append(out, "  "+toolTitleStyle.Render(displayPath(req.field("path"))))
		if old := req.field("old_string"); old != "" {
			for _, l := range clampRows(wrapPlain(old, width-6)) {
				out = append(out, "  "+diffDelSign.Render("- ")+diffDelLine.Render(l))
			}
		}
	default:
		for _, f := range req.fields {
			out = append(out, "  "+dimStyle.Render(f[0]+": ")+textStyle.Render(truncateRunes(f[1], width-len(f[0])-4)))
		}
	}
	if len(out) == 0 {
		out = append(out, "  "+dimStyle.Render(toolDisplayName(req.tool)))
	}
	return out
}

// renderQuestionBox frames a question from the agent above the input box.
func renderQuestionBox(question string, width int) string {
	width = max(width, 30)
	lines := []string{accentBoldStyle.Render(glyphMark + " muxd has a question"), ""}
	for _, l := range clampRows(wrapPlain(question, width-6)) {
		lines = append(lines, textStyle.Render(l))
	}
	return roundedBox(colAccentStrong).Width(width - 2).Render(strings.Join(lines, "\n"))
}

// wrapPlain wraps each line of s to width, keeping blank lines.
func wrapPlain(s string, width int) []string {
	var out []string
	for _, para := range strings.Split(strings.TrimRight(s, "\n"), "\n") {
		if strings.TrimSpace(para) == "" {
			out = append(out, "")
			continue
		}
		out = append(out, WrapWords(para, max(10, width))...)
	}
	return out
}

// clampRows keeps the first maxPreviewRows rows and notes how many were cut.
func clampRows(rows []string) []string {
	if len(rows) <= maxPreviewRows {
		return rows
	}
	extra := len(rows) - maxPreviewRows
	return append(rows[:maxPreviewRows:maxPreviewRows], glyphEllipsis+" +"+strconv.Itoa(extra)+" lines")
}
