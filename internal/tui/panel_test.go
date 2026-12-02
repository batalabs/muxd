// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"testing"
)

func TestComputePaneWidths_RightOpen(t *testing.T) {
	w := computePaneWidths(150, rightPaneNarrow)
	if w.right != 26 {
		t.Errorf("right = %d, want 26", w.right)
	}
	if w.chat != 124 {
		t.Errorf("chat = %d, want 124 (150 - 26)", w.chat)
	}
}

func TestComputePaneWidths_AutoCollapseRightBelow120(t *testing.T) {
	w := computePaneWidths(115, rightPaneNarrow)
	if w.right != 0 {
		t.Errorf("right should auto-hide below 120 cols, got width %d", w.right)
	}
	if w.chat != 115 {
		t.Errorf("chat = %d, want 115 (full width)", w.chat)
	}
}

func TestComputePaneWidths_UserClosedRight(t *testing.T) {
	w := computePaneWidths(150, rightPaneHidden)
	if w.right != 0 {
		t.Errorf("right should be hidden when user closed, got %d", w.right)
	}
	if w.chat != 150 {
		t.Errorf("chat = %d, want 150 (full width)", w.chat)
	}
}

func TestComputePaneWidths_Wide(t *testing.T) {
	w := computePaneWidths(150, rightPaneWide)
	if w.right != 40 {
		t.Errorf("wide right = %d, want 40", w.right)
	}
	if w.chat != 110 {
		t.Errorf("wide chat = %d, want 110 (150 - 40)", w.chat)
	}
}

func TestComputePaneWidths_WideAutoCollapseBelow120(t *testing.T) {
	w := computePaneWidths(115, rightPaneWide)
	if w.right != 0 {
		t.Errorf("wide should also auto-hide below 120 cols, got %d", w.right)
	}
}

func TestPrettyOSName(t *testing.T) {
	tests := []struct{ in, want string }{
		{"darwin", "macOS"},
		{"linux", "Linux"},
		{"windows", "Windows"},
		{"freebsd", "FreeBSD"},
		{"plan9", "Plan9"},
		{"", ""},
	}
	for _, tc := range tests {
		if got := prettyOSName(tc.in); got != tc.want {
			t.Errorf("prettyOSName(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestParseTodosFromResult(t *testing.T) {
	t.Run("todo_write JSON format", func(t *testing.T) {
		result := "Updated todo list (3 items):\n[\n  {\"id\":\"1\",\"title\":\"First done item\",\"status\":\"completed\"},\n  {\"id\":\"2\",\"title\":\"Second in progress\",\"status\":\"in_progress\"},\n  {\"id\":\"3\",\"title\":\"Third pending\",\"status\":\"pending\"}\n]"
		got := parseTodosFromResult(result)
		if len(got) != 3 {
			t.Fatalf("expected 3 items, got %d", len(got))
		}
		if got[0].Status != "completed" || got[0].Title != "First done item" {
			t.Errorf("got[0] = %+v", got[0])
		}
		if got[1].Status != "in_progress" || got[1].Title != "Second in progress" {
			t.Errorf("got[1] = %+v", got[1])
		}
		if got[2].Status != "pending" || got[2].Title != "Third pending" {
			t.Errorf("got[2] = %+v", got[2])
		}
	})

	t.Run("todo_read line format", func(t *testing.T) {
		result := "[1] completed -First done item\n[2] in_progress -Second in progress\n[3] pending -Third pending\nExtra noise that should be ignored\n"
		got := parseTodosFromResult(result)
		if len(got) != 3 {
			t.Fatalf("expected 3 items, got %d", len(got))
		}
		if got[0].Status != "completed" || got[0].Title != "First done item" {
			t.Errorf("got[0] = %+v", got[0])
		}
		if got[1].Status != "in_progress" || got[1].Title != "Second in progress" {
			t.Errorf("got[1] = %+v", got[1])
		}
		if got[2].Status != "pending" || got[2].Title != "Third pending" {
			t.Errorf("got[2] = %+v", got[2])
		}
	})

	t.Run("empty result", func(t *testing.T) {
		got := parseTodosFromResult("Todo list is empty.")
		if len(got) != 0 {
			t.Errorf("expected 0 items for empty result, got %d", len(got))
		}
	})

	t.Run("todo_read with description", func(t *testing.T) {
		result := "[a] in_progress -Implement feature (see spec)\n[b] pending -Write tests"
		got := parseTodosFromResult(result)
		if len(got) != 2 {
			t.Fatalf("expected 2 items, got %d", len(got))
		}
		if got[0].Status != "in_progress" || got[0].Title != "Implement feature (see spec)" {
			t.Errorf("got[0] = %+v", got[0])
		}
		if got[1].Status != "pending" || got[1].Title != "Write tests" {
			t.Errorf("got[1] = %+v", got[1])
		}
	})
}

func TestToggleTodoStatus(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"pending", "in_progress"},
		{"in_progress", "completed"},
		{"completed", "pending"},
		{"unknown", "pending"},
		{"", "pending"},
	}
	for _, tc := range tests {
		got := toggleTodoStatus(tc.input)
		if got != tc.want {
			t.Errorf("toggleTodoStatus(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}

func TestAllTodosCompleted(t *testing.T) {
	tests := []struct {
		name  string
		todos []TodoCacheItem
		want  bool
	}{
		{"empty", nil, true},
		{"all completed", []TodoCacheItem{
			{Status: "completed", Title: "a"},
			{Status: "completed", Title: "b"},
		}, true},
		{"one pending", []TodoCacheItem{
			{Status: "completed", Title: "a"},
			{Status: "pending", Title: "b"},
		}, false},
		{"one in_progress", []TodoCacheItem{
			{Status: "completed", Title: "a"},
			{Status: "in_progress", Title: "b"},
		}, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := allTodosCompleted(tc.todos); got != tc.want {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestReversedStrings(t *testing.T) {
	got := reversedStrings([]string{"a", "b", "c", "d"})
	want := []string{"d", "c", "b", "a"}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("[%d] = %q, want %q", i, got[i], want[i])
		}
	}
	// must not mutate input
	in := []string{"x", "y"}
	_ = reversedStrings(in)
	if in[0] != "x" || in[1] != "y" {
		t.Errorf("reversedStrings mutated its input: %v", in)
	}
}

func TestMcpServersFromToolNames(t *testing.T) {
	got := mcpServersFromToolNames([]string{
		"mcp__github__create_issue",
		"mcp__github__list_prs",
		"mcp__sqlite__query",
		"bash",        // not an MCP tool — should be skipped
		"mcp__broken", // no second __ — should be skipped
	})
	want := []string{"github", "sqlite"}
	if len(got) != len(want) {
		t.Fatalf("got %d servers, want %d: %v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestRightPaneTodoHitTest(t *testing.T) {
	t.Run("no todos returns -1", func(t *testing.T) {
		m := Model{}
		if got := m.rightPaneTodoHitTest(5); got != -1 {
			t.Errorf("expected -1 for empty todosCache, got %d", got)
		}
	})

	t.Run("hit first todo without current tool or files", func(t *testing.T) {
		m := Model{
			todosCache: []TodoCacheItem{
				{Status: "pending", Title: "Task A"},
				{Status: "in_progress", Title: "Task B"},
			},
		}
		// row 0: title, row 1: blank,
		// row 2: "[tokens]──" header, row 3: tokens content, row 4: blank,
		// row 5: "[todos]──" header, row 6: first todo, row 7: second todo
		if got := m.rightPaneTodoHitTest(6); got != 0 {
			t.Errorf("expected index 0 at row 6, got %d", got)
		}
		if got := m.rightPaneTodoHitTest(7); got != 1 {
			t.Errorf("expected index 1 at row 7, got %d", got)
		}
	})

	t.Run("current tool below todos does not offset todo rows", func(t *testing.T) {
		// In the new vertical order, "now" comes AFTER todos, so an active tool
		// does not shift the todo rows.
		m := Model{
			turnCurrentTool: "bash",
			todosCache: []TodoCacheItem{
				{Status: "pending", Title: "Task A"},
			},
		}
		if got := m.rightPaneTodoHitTest(6); got != 0 {
			t.Errorf("expected index 0 at row 6 (tool below todos), got %d", got)
		}
	})

	t.Run("files below todos do not offset todo rows", func(t *testing.T) {
		// In the new vertical order, files come AFTER todos, so files do not
		// shift the todo rows.
		m := Model{
			turnFilesChanged: map[string]string{"foo.go": "M", "bar.go": "A"},
			todosCache: []TodoCacheItem{
				{Status: "pending", Title: "Task A"},
			},
		}
		if got := m.rightPaneTodoHitTest(6); got != 0 {
			t.Errorf("expected index 0 at row 6 (files below todos), got %d", got)
		}
	})

	t.Run("miss returns -1", func(t *testing.T) {
		m := Model{
			todosCache: []TodoCacheItem{
				{Status: "pending", Title: "Task A"},
			},
		}
		if got := m.rightPaneTodoHitTest(100); got != -1 {
			t.Errorf("expected -1 for out-of-range row, got %d", got)
		}
	})
}
