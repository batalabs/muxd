// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"strings"
	"testing"
)

func TestParseTableRow(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want []string
	}{
		{
			name: "simple two columns",
			in:   "| Rule | Detail |",
			want: []string{"Rule", "Detail"},
		},
		{
			name: "three columns with spacing",
			in:   "|  Name  |  Age  |  City  |",
			want: []string{"Name", "Age", "City"},
		},
		{
			name: "empty cells",
			in:   "| | data | |",
			want: []string{"", "data", ""},
		},
		{
			name: "no leading pipe handled",
			in:   " col1 | col2 |",
			want: []string{"col1", "col2"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ParseTableRow(tt.in)
			if len(got) != len(tt.want) {
				t.Fatalf("ParseTableRow(%q) returned %d cells, want %d: %v", tt.in, len(got), len(tt.want), got)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Errorf("cell[%d] = %q, want %q", i, got[i], tt.want[i])
				}
			}
		})
	}
}

func TestRenderTable(t *testing.T) {
	headers := []string{"Rule", "Detail"}
	rows := [][]string{
		{"def keyword", "Used to define every function"},
		{"return", "Optional"},
	}

	lines := RenderTable(headers, rows, 60)

	if len(lines) == 0 {
		t.Fatal("RenderTable returned empty output")
	}

	// Check box-drawing characters are present.
	joined := strings.Join(lines, "\n")
	for _, ch := range []string{"\u250c", "\u2510", "\u251c", "\u2524", "\u2514", "\u2518", "\u2500", "\u2502"} {
		if !strings.Contains(joined, ch) {
			t.Errorf("missing box-drawing character %q in table output", ch)
		}
	}

	// Check that header content appears.
	if !strings.Contains(joined, "Rule") {
		t.Error("header 'Rule' not found in table output")
	}
	if !strings.Contains(joined, "Detail") {
		t.Error("header 'Detail' not found in table output")
	}

	// Check data cells.
	if !strings.Contains(joined, "def keyword") {
		t.Error("cell 'def keyword' not found in table output")
	}
}

func TestRenderTable_EmptyRows(t *testing.T) {
	lines := RenderTable([]string{}, nil, 60)
	if lines != nil {
		t.Errorf("expected nil for empty headers, got %d lines", len(lines))
	}
}

func TestRenderTable_SingleColumn(t *testing.T) {
	headers := []string{"Name"}
	rows := [][]string{{"Alice"}, {"Bob"}}
	lines := RenderTable(headers, rows, 40)
	if len(lines) == 0 {
		t.Fatal("expected non-empty output")
	}
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "Alice") || !strings.Contains(joined, "Bob") {
		t.Error("cell contents should appear")
	}
}

func TestRenderTable_WideContentShrinks(t *testing.T) {
	headers := []string{"A very long header", "Another long header"}
	rows := [][]string{{"short", "short"}}
	// Width of 30 should force column shrinking
	lines := RenderTable(headers, rows, 30)
	if len(lines) == 0 {
		t.Fatal("expected non-empty output")
	}
}
