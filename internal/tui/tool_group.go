// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"fmt"
	"strings"
)

// groupKind is the family a tool call is summarised under.
type groupKind int

const (
	groupOther groupKind = iota
	groupExplore
	groupEdit
	groupRun
	groupTodo
)

// toolCall is one finished tool call.
type toolCall struct {
	name    string
	input   map[string]any
	result  string
	isError bool
}

// toolGroup is consecutive finished calls of one kind, drawn as a single
// summary ("• Explored └ Read a.go, b.go"). expanded shows each call's result.
type toolGroup struct {
	kind     groupKind
	calls    []toolCall
	expanded bool
}

// clone copies the group so a stored viewport block never aliases the live one.
func (g toolGroup) clone() toolGroup {
	g.calls = append([]toolCall(nil), g.calls...)
	return g
}

// groupKindOf sorts a tool into its summary family.
func groupKindOf(name string) groupKind {
	switch name {
	case "file_read", "grep", "glob", "list_files", "web_search", "web_fetch",
		"lsp", "go_lsp", "memory_read", "todo_read", "bash_output", "bash_list":
		return groupExplore
	case "file_edit", "file_write", "patch_apply":
		return groupEdit
	case "bash", "bash_background", "bash_kill":
		return groupRun
	case "todo_write":
		return groupTodo
	}
	return groupOther
}

// mergeable reports whether another call of kind joins this group.
func (g toolGroup) mergeable(kind groupKind) bool {
	return len(g.calls) > 0 && g.kind == kind && kind != groupOther && kind != groupTodo
}

// failed reports whether any call in the group failed.
func (g toolGroup) failed() bool {
	for _, c := range g.calls {
		if c.isError && !isDeclined(c.result) {
			return true
		}
	}
	return false
}

func isDeclined(result string) bool {
	return strings.HasPrefix(strings.TrimSpace(result), "User denied permission")
}

// title is the group's header word.
func (g toolGroup) title() string {
	switch g.kind {
	case groupExplore:
		return "Explored"
	case groupEdit:
		return "Edited"
	case groupRun:
		return "Ran"
	case groupTodo:
		return "Updated plan"
	}
	if len(g.calls) == 0 {
		return ""
	}
	return toolDisplayName(g.calls[0].name)
}

// renderToolGroup draws the group: a header, "└" children and, when some
// detail is hidden, a dim "+ Show details (ctrl+o)" line.
func renderToolGroup(g toolGroup, width int) string {
	width = max(width, 24)
	marker := doneMarker()
	if g.failed() {
		marker = badStyle.Render(glyphDot)
	}
	head := marker + " " + toolTitleStyle.Render(g.title())
	children, hidden := g.children(width - 4)
	lines := []string{head}
	for i, c := range children {
		prefix := "    "
		if i == 0 {
			prefix = dimStyle.Render("  └ ")
		}
		lines = append(lines, prefix+c)
	}
	switch {
	case g.expanded:
		lines = append(lines, dimStyle.Render("  − Hide details (ctrl+o)"))
	case hidden:
		lines = append(lines, dimStyle.Render("  + Show details (ctrl+o)"))
	}
	return strings.Join(lines, "\n")
}

// children returns the indented lines under the header and whether the
// collapsed view hides anything.
func (g toolGroup) children(width int) ([]string, bool) {
	switch g.kind {
	case groupExplore:
		return g.exploreChildren(width)
	case groupEdit:
		return g.editChildren(width)
	case groupRun:
		return g.runChildren(width)
	}
	var out []string
	hidden := false
	for _, c := range g.calls {
		if g.kind == groupOther {
			if args := toolArgs(c.name, c.input); args != "" {
				out = append(out, toolArgsStyle.Render(truncateRunes(args, width)))
			}
		}
		lines := toolResultLines(c.name, c.result, c.isError, width)
		if !g.expanded && len(lines) > 6 {
			lines, hidden = append(lines[:5:5], dimStyle.Render(fmt.Sprintf("%s +%d lines", glyphEllipsis, len(lines)-5))), true
		}
		out = append(out, lines...)
	}
	return out, hidden
}

// verb styles an action word in a summary line ("Read", "Search").
func verb(s string) string { return verbStyle.Render(s) }
