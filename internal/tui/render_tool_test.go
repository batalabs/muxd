// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/batalabs/muxd/internal/diff"
	"github.com/batalabs/muxd/internal/domain"
)

func TestSortedToolParams(t *testing.T) {
	t.Run("bash primary first", func(t *testing.T) {
		input := map[string]any{"timeout": "5s", "command": "ls -la", "cwd": "/tmp"}
		keys := SortedToolParams("bash", input)
		if keys[0] != "command" {
			t.Errorf("expected command first, got %q", keys[0])
		}
	})

	t.Run("file_read primary first", func(t *testing.T) {
		input := map[string]any{"encoding": "utf8", "path": "/etc/hosts"}
		keys := SortedToolParams("file_read", input)
		if keys[0] != "path" {
			t.Errorf("expected path first, got %q", keys[0])
		}
	})

	t.Run("unknown tool alphabetical", func(t *testing.T) {
		input := map[string]any{"z_key": "z", "a_key": "a", "m_key": "m"}
		keys := SortedToolParams("custom_tool", input)
		if keys[0] != "a_key" || keys[1] != "m_key" || keys[2] != "z_key" {
			t.Errorf("expected alphabetical, got %v", keys)
		}
	})

	t.Run("empty input", func(t *testing.T) {
		keys := SortedToolParams("bash", map[string]any{})
		if len(keys) != 0 {
			t.Errorf("expected empty, got %v", keys)
		}
	})
}

func TestTruncateParam(t *testing.T) {
	tests := []struct {
		name  string
		key   string
		val   any
		limit int
	}{
		{"short value unchanged", "key", "hello", 50},
		{"command has higher limit", "command", strings.Repeat("x", 90), 80},
		{"path has higher limit", "path", strings.Repeat("x", 210), 200},
		{"content has higher limit", "content", strings.Repeat("x", 210), 200},
		{"default limit", "other", strings.Repeat("x", 60), 50},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := TruncateParam(tt.key, tt.val)
			valStr := tt.val.(string)
			if len(valStr) <= tt.limit {
				if got != valStr {
					t.Errorf("short value should be unchanged")
				}
			} else {
				if len(got) > tt.limit+3 { // +3 for "..."
					t.Errorf("truncated value too long: %d > %d", len(got), tt.limit+3)
				}
				if !strings.HasSuffix(got, "...") {
					t.Error("truncated value should end with ...")
				}
			}
		})
	}
}

func TestToolResultHeader(t *testing.T) {
	tests := []struct {
		name     string
		toolName string
		result   string
		want     string
	}{
		{"file_read counts lines", "file_read", "line1\nline2\nline3", "Read 3 lines"},
		{"file_read ignores a trailing newline", "file_read", "one\n", "Read 1 line"},
		{"file_write keeps the first line", "file_write", "Wrote 3 bytes (1 lines) to a.go", "Wrote 3 bytes (1 lines) to a.go"},
		{"file_edit keeps the first line", "file_edit", "ok", "ok"},
		{"bash counts output", "bash", "output\nlines\nhere", "Ran · 3 lines of output"},
		{"grep no matches", "grep", "No matches found.", "No matches"},
		{"grep one match", "grep", "file.go:10:match", "Found 1 match"},
		{"grep with matches", "grep", "file.go:10:match\nfile.go:20:match", "Found 2 matches"},
		{"list_files empty", "list_files", "No entries found.", "Listed 0 entries"},
		{"list_files with entries", "list_files", "file1.go\nfile2.go", "Listed 2 entries"},
		{"unknown tool shows its output", "custom", "data", "data"},
		{"unknown tool collapses long output", "custom", "a\nb\nc", "a … +2 lines"},
		{"unknown tool without output", "custom", "", "Done"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ToolResultHeader(tt.toolName, tt.result); got != tt.want {
				t.Errorf("ToolResultHeader(%q, %q) = %q, want %q", tt.toolName, tt.result, got, tt.want)
			}
		})
	}
}

func TestFormatToolUse(t *testing.T) {
	tests := []struct {
		name  string
		block domain.ContentBlock
		width int
		want  string
	}{
		{"bash shows the command", domain.ContentBlock{ToolName: "bash", ToolInput: map[string]any{"command": "ls -la"}}, 80, "• Bash(ls -la)"},
		{"file tools show the path", domain.ContentBlock{ToolName: "file_read", ToolInput: map[string]any{"path": "internal/tui/view.go"}}, 80, "• Read(internal/tui/view.go)"},
		{"grep shows pattern and path", domain.ContentBlock{ToolName: "grep", ToolInput: map[string]any{"pattern": "TODO", "path": "cmd"}}, 80, `• Search(pattern: "TODO", path: cmd)`},
		{"todo_write has no arguments", domain.ContentBlock{ToolName: "todo_write", ToolInput: map[string]any{"todos": "[]"}}, 80, "• Update Todos"},
		{"unknown tool keeps its name", domain.ContentBlock{ToolName: "test_tool"}, 80, "• test_tool"},
		{"unknown tool lists parameters", domain.ContentBlock{ToolName: "x_tool", ToolInput: map[string]any{"b": 2, "a": "one"}}, 80, "• x_tool(a: one, b: 2)"},
		{"long arguments are cut to the width", domain.ContentBlock{ToolName: "bash", ToolInput: map[string]any{"command": strings.Repeat("x", 100)}}, 40, "• Bash(" + strings.Repeat("x", 31) + "…)"},
		{"multi-line commands collapse", domain.ContentBlock{ToolName: "bash", ToolInput: map[string]any{"command": "cd a\n  make"}}, 80, "• Bash(cd a make)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ansi.Strip(FormatToolUse(tt.block, tt.width))
			if got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
			if w := ansi.StringWidth(got); w > tt.width {
				t.Errorf("header is %d cells, wider than %d", w, tt.width)
			}
		})
	}
}

func TestFormatToolResult(t *testing.T) {
	editDiff := diff.DiffSentinel + "--- a/m.go\n+++ b/m.go\n@@ -4,3 +4,4 @@\n func main() {\n-\tprintln(1)\n+\tprintln(2)\n+\tprintln(3)\n }\n"
	todos := `Updated todo list (3 items):` + "\n" + `[{"title":"plan","status":"completed"},{"title":"build","status":"in_progress"},{"title":"ship","status":"pending"}]`
	tests := []struct {
		name     string
		tool     string
		result   string
		isError  bool
		width    int
		want     []string
		notWant  []string
		maxLines int // 0 = don't check
	}{
		{name: "read summary", tool: "file_read", result: "a\nb", width: 80, want: []string{"  ⎿  Read 2 lines"}},
		{name: "bash shows the first output lines", tool: "bash", result: "one\ntwo", width: 80, want: []string{"  ⎿  one", "     two"}},
		{name: "bash collapses long output", tool: "bash", result: strings.Repeat("line\n", 30), width: 80, want: []string{"… +26 lines"}, maxLines: 5},
		{name: "bash skips leading blank lines", tool: "bash", result: "\n\nPinging host", width: 80, want: []string{"  ⎿  Pinging host"}},
		{name: "bash without output", tool: "bash", result: "", width: 80, want: []string{"(No output)"}},
		{name: "errors are labeled", tool: "bash", result: "command failed\nexit 1", isError: true, width: 80, want: []string{"  ⎿  Error: command failed", "     exit 1"}},
		{name: "a denied tool reads as declined", tool: "bash", result: "User denied permission for bash.", isError: true, width: 80, want: []string{"Declined"}, notWant: []string{"Error"}},
		{name: "edits show stats and a numbered diff", tool: "file_edit", result: "Edited m.go" + editDiff, width: 80, want: []string{"Updated with 2 additions and 1 removal", "5 - ", "5 + ", "6 + ", "4   func main() {"}, notWant: []string{"@@", "+++"}},
		{name: "todo lists render as a checklist", tool: "todo_write", result: todos, width: 80, want: []string{"☒ plan", "◐ build", "☐ ship"}},
		{name: "carriage returns never reach the terminal", tool: "bash", result: "a\r\nb\r\n", width: 80, notWant: []string{"\r"}},
		{name: "narrow width still fits", tool: "bash", result: strings.Repeat("y", 200), width: 40, want: []string{"…"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ansi.Strip(FormatToolResult(tt.tool, tt.result, tt.isError, tt.width, 0))
			for _, w := range tt.want {
				if !strings.Contains(got, w) {
					t.Errorf("missing %q in:\n%s", w, got)
				}
			}
			for _, w := range tt.notWant {
				if strings.Contains(got, w) {
					t.Errorf("unexpected %q in:\n%s", w, got)
				}
			}
			for _, line := range strings.Split(got, "\n") {
				if w := ansi.StringWidth(line); w > tt.width {
					t.Errorf("line %q is %d cells, wider than %d", line, w, tt.width)
				}
			}
			if tt.maxLines > 0 && strings.Count(got, "\n")+1 > tt.maxLines {
				t.Errorf("expected at most %d lines, got:\n%s", tt.maxLines, got)
			}
		})
	}
}
