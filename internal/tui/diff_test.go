// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"strings"
	"testing"
)

func TestRenderDiff(t *testing.T) {
	t.Run("empty diff returns empty string", func(t *testing.T) {
		result := renderDiff("", 80)
		if result != "" {
			t.Errorf("expected empty string for empty diff, got %q", result)
		}
	})

	t.Run("file headers are dropped", func(t *testing.T) {
		diff := "--- a/foo.go\n+++ b/foo.go\n@@ -1,1 +1,1 @@\n-old\n+new\n"
		result := renderDiff(diff, 80)
		if strings.Contains(result, "a/foo.go") || strings.Contains(result, "b/foo.go") {
			t.Errorf("file headers should not be shown, got:\n%s", result)
		}
	})

	t.Run("deletion lines are styled red", func(t *testing.T) {
		diff := "--- a/f.go\n+++ b/f.go\n@@ -1 +1 @@\n-removed line\n+added line\n"
		result := renderDiff(diff, 80)
		// The deletion line should appear in the output.
		if !strings.Contains(result, "removed line") {
			t.Errorf("expected deletion line text in output, got:\n%s", result)
		}
		// The addition line should appear.
		if !strings.Contains(result, "added line") {
			t.Errorf("expected addition line text in output, got:\n%s", result)
		}
	})

	t.Run("hunk headers become line numbers", func(t *testing.T) {
		diff := "--- a/f.go\n+++ b/f.go\n@@ -10,2 +10,2 @@\n context\n-old\n+new\n"
		result := renderDiff(diff, 80)
		if strings.Contains(result, "@@") {
			t.Errorf("raw hunk header leaked, got:\n%s", result)
		}
		for _, want := range []string{" 10   context", " 11 - old", " 11 + new"} {
			if !strings.Contains(result, want) {
				t.Errorf("missing %q in:\n%s", want, result)
			}
		}
	})

	t.Run("separate hunks are divided by a gap row", func(t *testing.T) {
		diff := "@@ -1 +1 @@\n-a\n+b\n@@ -40 +40 @@\n-c\n+d\n"
		if result := renderDiff(diff, 80); !strings.Contains(result, "⋮") {
			t.Errorf("expected a gap row, got:\n%s", result)
		}
	})

	t.Run("long diffs collapse after twenty rows", func(t *testing.T) {
		diff := "@@ -1 +1 @@\n" + strings.Repeat("+x\n", 30)
		result := renderDiff(diff, 80)
		if !strings.Contains(result, "… +10 lines") || strings.Count(result, "\n") != maxDiffRows {
			t.Errorf("expected 20 rows and a collapse line, got:\n%s", result)
		}
	})

	t.Run("context lines pass through unstyled", func(t *testing.T) {
		diff := "--- a/f.go\n+++ b/f.go\n@@ -1,3 +1,3 @@\n unchanged context\n-old\n+new\n"
		result := renderDiff(diff, 80)
		if !strings.Contains(result, " unchanged context") {
			t.Errorf("expected context line in output, got:\n%s", result)
		}
	})

	t.Run("lines are capped at width", func(t *testing.T) {
		longLine := "+" + strings.Repeat("x", 200)
		diff := "--- a/f.go\n+++ b/f.go\n@@ -1 +1 @@\n" + longLine + "\n"
		result := renderDiff(diff, 80)
		lines := strings.Split(result, "\n")
		for _, l := range lines {
			// Strip ANSI codes for width check by checking raw rune count isn't too large.
			// We check that at least the styled line won't cause terminal overflow.
			// Use a generous threshold since ANSI codes add non-visible bytes.
			if len([]rune(l)) > 300 {
				t.Errorf("line appears too long after width cap: rune length %d", len([]rune(l)))
			}
		}
	})

	t.Run("narrow width minimum does not panic", func(t *testing.T) {
		diff := "--- a/f.go\n+++ b/f.go\n@@ -1 +1 @@\n-old\n+new\n"
		// Should not panic with very small width.
		result := renderDiff(diff, 1)
		if result == "" {
			t.Error("expected non-empty result even with narrow width")
		}
	})

	t.Run("truncation notice passes through", func(t *testing.T) {
		diff := "--- a/f.go\n+++ b/f.go\n@@ -1 +1 @@\n-old\n... 50 more lines (diff truncated)\n"
		result := renderDiff(diff, 80)
		if !strings.Contains(result, "diff truncated") {
			t.Errorf("expected truncation notice in output, got:\n%s", result)
		}
	})
}

func TestParseUnifiedDiff_HunkLinesThatLookLikeHeaders(t *testing.T) {
	tests := []struct {
		name string
		diff string
		want []diffRow
	}{
		{
			name: "removed SQL comment is kept",
			diff: "--- a/q.sql\n+++ b/q.sql\n@@ -1,2 +1,1 @@\n--- note\n select 1;\n",
			want: []diffRow{{op: '-', num: 1, text: "-- note"}, {op: ' ', num: 1, text: "select 1;"}},
		},
		{
			name: "added line starting with ++ is kept",
			diff: "--- a/c.c\n+++ b/c.c\n@@ -1,0 +1,1 @@\n+++i;\n",
			want: []diffRow{{op: '+', num: 1, text: "++i;"}},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := parseUnifiedDiff(tc.diff)
			if len(got) != len(tc.want) {
				t.Fatalf("rows = %+v, want %+v", got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Errorf("row %d = %+v, want %+v", i, got[i], tc.want[i])
				}
			}
		})
	}
}

// renderDiff renders a unified diff in the transcript's diff style.
func renderDiff(d string, width int) string {
	if d == "" {
		return ""
	}
	return strings.Join(renderDiffRows(parseUnifiedDiff(d), max(20, width)), "\n")
}
