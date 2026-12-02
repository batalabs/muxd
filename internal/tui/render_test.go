// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// ---------------------------------------------------------------------------
// Horizontal rule tests
// ---------------------------------------------------------------------------

func TestRenderAssistantLines_HorizontalRule(t *testing.T) {
	tests := []struct {
		name string
		in   string
	}{
		{"triple dash", "---"},
		{"long dash", "-----"},
		{"triple asterisk", "***"},
		{"triple underscore", "___"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			lines := RenderAssistantLines(tt.in, 60)
			if len(lines) == 0 {
				t.Fatal("expected at least one line for HR")
			}
			if !strings.Contains(lines[0], "\u2500") {
				t.Errorf("HR line should contain box-drawing character, got: %q", lines[0])
			}
		})
	}
}

// ---------------------------------------------------------------------------
// Table detection in RenderAssistantLines
// ---------------------------------------------------------------------------

func TestRenderAssistantLines_Table(t *testing.T) {
	input := "| Name | Age |\n| --- | --- |\n| Alice | 30 |\n| Bob | 25 |"
	lines := RenderAssistantLines(input, 60)
	joined := strings.Join(lines, "\n")

	if !strings.Contains(joined, "\u250c") {
		t.Error("table should contain box-drawing top-left corner")
	}
	if !strings.Contains(joined, "Alice") {
		t.Error("table should contain 'Alice'")
	}
	if !strings.Contains(joined, "Bob") {
		t.Error("table should contain 'Bob'")
	}
}

func TestRenderAssistantLines_TableAtEndOfContent(t *testing.T) {
	input := "Here is a table:\n\n| A | B |\n| - | - |\n| 1 | 2 |"
	lines := RenderAssistantLines(input, 60)
	joined := strings.Join(lines, "\n")

	if !strings.Contains(joined, "\u250c") {
		t.Error("table at end of content should still render")
	}
}

func TestRenderAssistantLines_TableWithoutOuterPipes(t *testing.T) {
	// Tables where rows don't have leading/trailing pipes should still render.
	input := "Name | Age | City\n--- | --- | ---\nAlice | 30 | NYC\nBob | 25 | LA"
	lines := RenderAssistantLines(input, 60)
	joined := strings.Join(lines, "\n")

	if !strings.Contains(joined, "\u250c") {
		t.Error("table without outer pipes should contain box-drawing top-left corner")
	}
	if !strings.Contains(joined, "Alice") {
		t.Error("table should contain 'Alice'")
	}
	if !strings.Contains(joined, "Bob") {
		t.Error("table should contain 'Bob'")
	}
	// The header row should NOT appear as plain text before the table.
	for _, line := range lines {
		if line == "Name | Age | City" {
			t.Error("header row should not appear as plain text -- it should be rendered inside the table")
		}
	}
}

func TestRenderAssistantLines_PendingTableHeaderSkipped(t *testing.T) {
	// During streaming, a table header may arrive before the separator.
	// It should be skipped (not rendered as plain text) so it doesn't flash.
	input := "Some intro text.\n\n| Name | Age |"
	lines := RenderAssistantLines(input, 60)
	joined := strings.Join(lines, "\n")

	if strings.Contains(joined, "| Name | Age |") {
		t.Error("pending table header at end of content should not appear as plain text")
	}
	if !strings.Contains(joined, "Some intro text.") {
		t.Error("text before the pending header should still render")
	}
}

func TestRenderAssistantLines_PendingLooseTableHeaderSkipped(t *testing.T) {
	input := "Some intro text.\n\nName | Age | City"
	lines := RenderAssistantLines(input, 60)
	joined := strings.Join(lines, "\n")

	if strings.Contains(joined, "Name | Age | City") {
		t.Error("pending loose table header should not appear as plain text")
	}
}

// ---------------------------------------------------------------------------
// Nested list tests
// ---------------------------------------------------------------------------

func TestParseBulletLine(t *testing.T) {
	tests := []struct {
		name       string
		line       string
		wantIndent int
		wantItem   string
		wantOK     bool
	}{
		{"top-level dash", "- item", 0, "item", true},
		{"indented dash", "  - sub item", 2, "sub item", true},
		{"deeply indented", "    - deep", 4, "deep", true},
		{"plus marker", "+ item", 0, "item", true},
		{"asterisk marker", "* item", 0, "item", true},
		{"not a bullet", "regular text", 0, "", false},
		{"horizontal rule not bullet", "***", 0, "", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			indent, item, ok := ParseBulletLine(tt.line)
			if ok != tt.wantOK {
				t.Fatalf("ok = %v, want %v", ok, tt.wantOK)
			}
			if !ok {
				return
			}
			if indent != tt.wantIndent {
				t.Errorf("indent = %d, want %d", indent, tt.wantIndent)
			}
			if item != tt.wantItem {
				t.Errorf("item = %q, want %q", item, tt.wantItem)
			}
		})
	}
}

func TestRenderAssistantLines_NestedBullets(t *testing.T) {
	input := "- top level\n  - nested item\n    - deep nested"
	lines := RenderAssistantLines(input, 60)
	if len(lines) != 3 {
		t.Fatalf("expected 3 lines, got %d: %v", len(lines), lines)
	}
	// First line should have no leading indent.
	if strings.HasPrefix(lines[0], " ") {
		t.Error("top-level bullet should not be indented")
	}
	// Second line should have some indent.
	if !strings.HasPrefix(lines[1], "  ") {
		t.Error("nested bullet should be indented")
	}
}

func TestRenderAssistantLines_Blockquote(t *testing.T) {
	input := "> This is a quote"
	lines := RenderAssistantLines(input, 60)
	if len(lines) == 0 {
		t.Fatal("expected at least one line for blockquote")
	}
	if !strings.HasPrefix(ansi.Strip(lines[0]), "> ") {
		t.Errorf("blockquote should keep its > marker, got: %q", lines[0])
	}
	if !strings.Contains(lines[0], "This is a quote") {
		t.Error("blockquote content should be preserved")
	}
}

func TestRenderAssistantLines_NumberedListIndented(t *testing.T) {
	input := "  1. indented item"
	lines := RenderAssistantLines(input, 60)
	if len(lines) == 0 {
		t.Fatal("expected at least one line")
	}
	if !strings.HasPrefix(lines[0], "  ") {
		t.Error("indented numbered item should preserve indentation")
	}
}

func TestTruncateToWidth(t *testing.T) {
	tests := []struct {
		name  string
		in    string
		width int
		want  string
	}{
		{"ascii fits", "hello", 10, "hello"},
		{"ascii truncated", "hello world", 5, "hello"},
		{"empty string", "", 5, ""},
		{"unicode em dash", "a\u2014b", 3, "a\u2014b"},
		{"unicode truncated", "a\u2014b\u2014c", 3, "a\u2014b"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := TruncateToWidth(tt.in, tt.width)
			if got != tt.want {
				t.Errorf("TruncateToWidth(%q, %d) = %q, want %q", tt.in, tt.width, got, tt.want)
			}
		})
	}
}

func TestWrapWords(t *testing.T) {
	tests := []struct {
		name      string
		input     string
		width     int
		wantLines int
	}{
		{"empty", "", 40, 1},
		{"fits in one line", "hello world", 40, 1},
		{"wraps at word boundary", "hello world foo bar", 11, 2},
		{"long word hard breaks", strings.Repeat("x", 25), 10, 3},
		{"width below min uses 10", "hello world", 5, 2}, // "hello world" is 11 chars > min width 10
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := WrapWords(tt.input, tt.width)
			if len(got) != tt.wantLines {
				t.Errorf("WrapWords(%q, %d) = %d lines, want %d: %v", tt.input, tt.width, len(got), tt.wantLines, got)
			}
		})
	}
}

func TestIsLastNonEmptyLine(t *testing.T) {
	lines := []string{"hello", "world", "", ""}
	if isLastNonEmptyLine(lines, 0) {
		t.Error("line 0 is not the last non-empty line")
	}
	if !isLastNonEmptyLine(lines, 1) {
		t.Error("line 1 should be the last non-empty line")
	}
}
