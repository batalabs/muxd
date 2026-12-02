// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/batalabs/muxd/internal/diff"
)

// assistantRenderSample exercises every block type RenderAssistantLines knows.
const assistantRenderSample = "# Heading one\n" +
	"Intro paragraph with **bold**, `code`, ~~gone~~ and a [link](https://example.com) that is long enough to wrap across more than one line at this width.\n" +
	"\n" +
	"---\n" +
	"> a quoted line that also needs wrapping because it keeps going and going\n" +
	">\n" +
	"- bullet one\n" +
	"  - nested bullet with enough words to wrap onto a continuation line here\n" +
	"1. first\n" +
	"  2. indented second item that is long enough to wrap onto the next line\n" +
	"\n" +
	"| a | b |\n" +
	"|---|---|\n" +
	"| 1 | 2 | 3 |\n" +
	"| 4 |\n" +
	"after table\n" +
	"inline fence```go\n" +
	"fmt.Println(\"hi\")\n" +
	"```\n" +
	"```\n" +
	"python\n" +
	"print(1)\n" +
	"```\n" +
	"```\n" +
	"plain text block\n" +
	"```\n" +
	"x | y\n" +
	"--|--\n" +
	"5 | 6\n" +
	"```sh\n" +
	"echo unterminated"

// TestRenderAssistantLines_Golden pins the exact output so refactors of the
// renderer cannot change behavior. Regenerate with UPDATE_GOLDEN=1.
func TestRenderAssistantLines_Golden(t *testing.T) {
	tests := []struct {
		name  string
		in    string
		width int
	}{
		{name: "full sample", in: assistantRenderSample, width: 40},
		{name: "narrow width clamps", in: assistantRenderSample, width: 5},
		{name: "pending table header", in: "text\n| a | b |", width: 60},
		{name: "pending table row", in: "| a | b |\n|---|---|\n| 1 | 2 |\n| 3", width: 60},
		{name: "crlf input", in: "line one\r\nline two\r\n", width: 60},
	}
	var got strings.Builder
	for _, tc := range tests {
		got.WriteString("== " + tc.name + " width=" + strconv.Itoa(tc.width) + "\n")
		for _, line := range RenderAssistantLines(tc.in, tc.width) {
			got.WriteString(strconv.Quote(line) + "\n")
		}
	}
	path := filepath.Join("testdata", "assistant_lines.golden")
	if os.Getenv("UPDATE_GOLDEN") != "" {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading golden file (run with UPDATE_GOLDEN=1 to create it): %v", err)
	}
	if got.String() != strings.ReplaceAll(string(want), "\r\n", "\n") {
		t.Errorf("RenderAssistantLines output changed.\n--- got ---\n%s\n--- want ---\n%s", got.String(), want)
	}
}

// TestRenderToolBlocks_Golden pins the layout of tool summaries (header,
// "└" children, previews, diff, details hint) with styling stripped.
// Regenerate with UPDATE_GOLDEN=1.
func TestRenderToolBlocks_Golden(t *testing.T) {
	editDiff := diff.DiffSentinel + "--- a/main.go\n+++ b/main.go\n@@ -4,4 +4,5 @@\n import \"fmt\"\n \n func main() {\n-\tfmt.Println(\"hello\")\n+\tfmt.Println(\"hello, muxd\")\n+\tfmt.Println(\"ready\")\n }\n"
	read := func(p string) toolCall {
		return toolCall{name: "file_read", input: map[string]any{"path": p}, result: "   1 │ package tui\n   2 │\n   3 │ import"}
	}
	grep := toolCall{name: "grep", input: map[string]any{"pattern": "TODO", "path": "internal"}, result: "a.go:1:TODO\nb.go:9:TODO"}
	bash := toolCall{name: "bash", input: map[string]any{"command": "go test ./..."}, result: "ok  a\nok  b\nok  c\nok  d\nok  e\nok  f"}
	tests := []struct {
		name  string
		group toolGroup
		width int
	}{
		{"explored, reads merged", toolGroup{kind: groupExplore, calls: []toolCall{read("internal/tui/view.go"), read("go.mod"), grep}}, 80},
		{"explored, details shown", toolGroup{kind: groupExplore, expanded: true, calls: []toolCall{read("go.mod"), grep}}, 80},
		{"edited with diff", toolGroup{kind: groupEdit, calls: []toolCall{{name: "file_edit", input: map[string]any{"path": "main.go"}, result: "Edited main.go" + editDiff}}}, 80},
		{"ran with preview", toolGroup{kind: groupRun, calls: []toolCall{bash}}, 80},
		{"ran and failed", toolGroup{kind: groupRun, calls: []toolCall{{name: "bash", input: map[string]any{"command": "make"}, result: "make: *** No rule to make target", isError: true}}}, 80},
		{"declined edit", toolGroup{kind: groupEdit, calls: []toolCall{{name: "file_write", input: map[string]any{"path": "x.go"}, result: "User denied permission for file_write.", isError: true}}}, 80},
		{"plan", toolGroup{kind: groupTodo, calls: []toolCall{{name: "todo_write", result: "Updated todo list (2 items):\n[{\"title\":\"plan\",\"status\":\"completed\"},{\"title\":\"build\",\"status\":\"in_progress\"}]"}}}, 80},
		{"other tool", toolGroup{kind: groupOther, calls: []toolCall{{name: "memory_write", input: map[string]any{"key": "db"}, result: "Saved db"}}}, 80},
		{"narrow edit", toolGroup{kind: groupEdit, calls: []toolCall{{name: "file_edit", input: map[string]any{"path": "main.go"}, result: "Edited" + editDiff}}}, 40},
	}
	var got strings.Builder
	for _, tc := range tests {
		got.WriteString("== " + tc.name + " width=" + strconv.Itoa(tc.width) + "\n")
		got.WriteString(ansi.Strip(renderToolGroup(tc.group, tc.width)) + "\n")
	}
	checkGolden(t, "tool_blocks.golden", got.String())
}

// checkGolden compares got with testdata/name, rewriting it when
// UPDATE_GOLDEN is set.
func checkGolden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if os.Getenv("UPDATE_GOLDEN") != "" {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading golden file (run with UPDATE_GOLDEN=1 to create it): %v", err)
	}
	if got != strings.ReplaceAll(string(want), "\r\n", "\n") {
		t.Errorf("%s changed.\n--- got ---\n%s\n--- want ---\n%s", name, got, want)
	}
}
