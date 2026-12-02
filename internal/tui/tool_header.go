// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// toolState is where a tool call is in its life; it colors the bullet.
type toolState int

const (
	toolRunning toolState = iota
	toolDone
	toolFailed
)

// toolDisplayNames maps tool names to the short titles shown in the
// transcript, e.g. "● Read(main.go)".
var toolDisplayNames = map[string]string{
	"file_read":       "Read",
	"file_write":      "Write",
	"file_edit":       "Update",
	"patch_apply":     "Patch",
	"bash":            "Bash",
	"bash_background": "Background",
	"bash_output":     "BashOutput",
	"bash_kill":       "BashKill",
	"bash_list":       "BashList",
	"grep":            "Search",
	"glob":            "Find",
	"list_files":      "List",
	"web_search":      "WebSearch",
	"web_fetch":       "Fetch",
	"http_request":    "HTTP",
	"todo_write":      "Update Todos",
	"todo_read":       "Read Todos",
	"task":            "Task",
	"ask_user":        "Ask",
	"memory_write":    "Remember",
	"memory_read":     "Recall",
	"consult":         "Consult",
	"lsp":             "LSP",
	"go_lsp":          "LSP",
	"compact_context": "Compact",
}

// toolDisplayName is the title for a tool; unknown tools keep their name.
func toolDisplayName(name string) string {
	if d, ok := toolDisplayNames[name]; ok {
		return d
	}
	return name
}

// toolBullet is the marker before a tool call: a spinner in the accent while
// it runs, a calm muted-green dot when done, and red only when it failed.
func toolBullet(state toolState, frame int) string {
	switch state {
	case toolDone:
		return doneMarker()
	case toolFailed:
		return badStyle.Render(glyphDot)
	}
	return accentStyle.Render(spinFrames[frame%len(spinFrames)])
}

// spinFrames is the smooth spinner drawn in front of a running tool call.
var spinFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

// renderToolHeader draws "● Title(args)" on one line that fits width.
func renderToolHeader(name string, input map[string]any, state toolState, frame, width int) string {
	title := toolDisplayName(name)
	args := toolArgs(name, input)
	room := width - lipgloss.Width(title) - 4
	if room < 8 {
		room = 8
	}
	head := toolBullet(state, frame) + " " + toolTitleStyle.Render(title)
	if args != "" {
		head += toolArgsStyle.Render("(" + truncateRunes(args, room) + ")")
	}
	return head
}

// toolArgs is the compact argument summary shown in parentheses.
func toolArgs(name string, input map[string]any) string {
	str := func(key string) string {
		v, _ := input[key].(string)
		return strings.TrimSpace(v)
	}
	switch name {
	case "file_read", "file_write", "file_edit", "patch_apply", "list_files":
		return displayPath(str("path"))
	case "bash", "bash_background":
		return oneLine(str("command"))
	case "grep":
		args := fmt.Sprintf("pattern: %q", str("pattern"))
		if p := str("path"); p != "" {
			args += ", path: " + displayPath(p)
		}
		return args
	case "glob":
		return str("pattern")
	case "web_fetch", "http_request":
		return str("url")
	case "web_search":
		return str("query")
	case "task":
		return str("description")
	case "todo_write", "todo_read", "memory_read", "compact_context":
		return ""
	}
	return genericToolArgs(name, input)
}

// genericToolArgs lists every parameter as "key: value".
func genericToolArgs(name string, input map[string]any) string {
	keys := SortedToolParams(name, input)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+": "+oneLine(TruncateParam(k, input[k])))
	}
	return strings.Join(parts, ", ")
}

// displayPath shows a path relative to the working directory when it is
// inside it, so transcript lines stay short.
func displayPath(p string) string {
	if p == "" || !filepath.IsAbs(p) {
		return filepath.ToSlash(p)
	}
	if rel, err := filepath.Rel(MustGetwd(), p); err == nil && !strings.HasPrefix(rel, "..") {
		return filepath.ToSlash(rel)
	}
	return p
}

// oneLine collapses whitespace runs, including newlines, to single spaces.
func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// truncateRunes cuts s to at most n cells, ending with "…" when cut.
func truncateRunes(s string, n int) string {
	if lipgloss.Width(s) <= n {
		return s
	}
	r := []rune(s)
	for len(r) > 0 && lipgloss.Width(string(r)) > n-1 {
		r = r[:len(r)-1]
	}
	return string(r) + glyphEllipsis
}
