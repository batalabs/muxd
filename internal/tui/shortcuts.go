// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/batalabs/muxd/internal/domain"
)

// shortcutLabels shortens keyBindings actions for the compact "?" panel.
var shortcutLabels = map[string]string{
	"Ctrl+C":             "stop · twice to quit",
	"Esc":                "stop or clear",
	"Tab":                "complete /cmd or @file",
	"↑ / ↓":              "message history",
	"Drag":               "select and copy",
	"Ctrl+S":             "terminal select",
	"Ctrl+Y":             "copy last reply",
	"Ctrl+K":             "copy conversation",
	"Ctrl+R":             "past sessions",
	"Ctrl+O":             "tool details",
	"Ctrl+J":             "new line",
	"Ctrl+V, Insert":     "paste",
	"Ctrl+A / Ctrl+E":    "line start / end",
	"PgUp / PgDn, wheel": "scroll",
	"F2":                 "activity panel",
	"F3":                 "choose worker",
	"F4":                 "dashboard",
	":":                  "command without /",
	"Shift+Tab":          "permission mode",
	"Ctrl+D":             "quit",
	"Enter":              "send",
}

// shortcutItems are the panel's entries: a few prefixes, then every key.
func shortcutItems() [][2]string {
	items := [][2]string{{"/", "commands"}, {"@", "mention a file"}}
	for _, k := range keyBindings {
		label := k.Action
		if s, ok := shortcutLabels[k.Keys]; ok {
			label = s
		}
		items = append(items, [2]string{k.Keys, label})
	}
	return items
}

// renderShortcuts is the compact panel "?" opens under the input box, laid
// out in as many columns as fit.
func (m Model) renderShortcuts(width int) string {
	items := shortcutItems()
	cell := 0
	for _, it := range items {
		cell = max(cell, lipgloss.Width(it[0])+lipgloss.Width(it[1])+4)
	}
	cols := max(1, min(3, (width-2)/cell))
	rows := (len(items) + cols - 1) / cols
	lines := make([]string, rows)
	for i, it := range items {
		r, c := i%rows, i/rows
		text := accentStyle.Render(it[0]) + " " + dimStyle.Render(it[1])
		if c < cols-1 {
			text = padRight(text, cell)
		}
		lines[r] += text
	}
	for i := range lines {
		lines[i] = "  " + TruncateToWidth(lines[i], max(10, width-2))
	}
	return strings.Join(lines, "\n")
}

// menuVisible reports whether a completion list shows under the box: while
// cycling completions, or while typing a slash command name.
func (m Model) menuVisible() bool {
	if m.completionOn && len(m.completions) > 0 {
		return true
	}
	return len(m.liveSlashSuggestions()) > 0
}

// liveSlashSuggestions are the commands matching a slash command name being
// typed (no space yet), shown before Tab is pressed.
func (m Model) liveSlashSuggestions() []string {
	if m.completionOn || m.turnActive || m.pendingAsk || !strings.HasPrefix(m.input, "/") || strings.ContainsAny(m.input, " \n") {
		return nil
	}
	return ComputeCompletions(m.input, nil)
}

// menuItems returns the rows of the completion list and the highlighted row.
func (m Model) menuItems() ([]string, int) {
	if m.completionOn {
		return m.completions, m.completionIdx
	}
	return m.liveSlashSuggestions(), 0
}

// renderCompletionList draws up to eight completions, the highlighted one in
// the accent, with each command's description in a dim second column.
func (m Model) renderCompletionList(width int) string {
	items, sel, start, end := m.menuWindow()
	nameW := 0
	for _, it := range items[start:end] {
		nameW = max(nameW, lipgloss.Width(it))
	}
	nameW = min(nameW+2, max(12, width/2))
	var lines []string
	for i := start; i < end; i++ {
		name := truncateRunes(items[i], nameW-1)
		desc := completionDescription(items[i])
		nameStyle, descStyle := mutedStyle, dimStyle
		if i == sel {
			nameStyle, descStyle = accentBoldStyle, accentStyle
		}
		line := "  " + nameStyle.Render(padRight(name, nameW))
		if desc != "" && width-nameW-4 > 10 {
			line += descStyle.Render(truncateRunes(desc, width-nameW-4))
		}
		lines = append(lines, line)
	}
	if extra := len(items) - end; extra > 0 {
		lines = append(lines, dimStyle.Render(fmt.Sprintf("  %s %d more", glyphEllipsis, extra)))
	}
	return strings.Join(lines, "\n")
}

// completionDescription is the one-line description of a slash command.
func completionDescription(item string) string {
	if !strings.HasPrefix(item, "/") || strings.Contains(strings.TrimSpace(item), " ") {
		return ""
	}
	if c, ok := domain.FindCommand(strings.TrimSpace(item)); ok {
		return c.Description
	}
	return ""
}
