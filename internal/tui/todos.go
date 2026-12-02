// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"encoding/json"
	"strings"
)

// TodoCacheItem is a TUI-local snapshot of a single todo entry for the right pane.
type TodoCacheItem struct {
	Status string // "pending", "in_progress", "completed"
	Title  string
}

// parseTodosFromResult extracts todo entries from a todo_write or todo_read result.
//
// todo_write returns JSON embedded after a header line:
//
//	"Updated todo list (N items):\n[{\"id\":\"1\",\"title\":\"...\",\"status\":\"...\"}]"
//
// todo_read returns lines shaped like "[id] status-title" (e.g. "[1] pending-Do thing").
// Lines that don't match either format are ignored.
func parseTodosFromResult(result string) []TodoCacheItem {
	// Try JSON path first (todo_write output).
	if idx := strings.Index(result, "["); idx != -1 {
		jsonPart := result[idx:]
		// Only attempt if it looks like a JSON array.
		if strings.HasPrefix(strings.TrimSpace(jsonPart), "[") {
			var raw []struct {
				Title  string `json:"title"`
				Status string `json:"status"`
			}
			if err := json.Unmarshal([]byte(jsonPart), &raw); err == nil && len(raw) > 0 {
				items := make([]TodoCacheItem, 0, len(raw))
				for _, r := range raw {
					if r.Title == "" {
						continue
					}
					status := r.Status
					if status == "" {
						status = "pending"
					}
					items = append(items, TodoCacheItem{Status: status, Title: r.Title})
				}
				return items
			}
		}
	}

	// Fall back to line-based parsing for todo_read output.
	// todo_read formats each line as "[id] status -title"
	// e.g. "[1] pending -Do the thing".
	var items []TodoCacheItem
	for _, line := range strings.Split(result, "\n") {
		trimmed := strings.TrimSpace(line)
		// Must start with "[" and contain "] "
		if !strings.HasPrefix(trimmed, "[") {
			continue
		}
		closeIdx := strings.Index(trimmed, "] ")
		if closeIdx < 0 {
			continue
		}
		rest := trimmed[closeIdx+2:] // "status -title"
		if rest == "" {
			continue
		}
		// Find the " -" separator between status and title.
		sepIdx := strings.Index(rest, " -")
		if sepIdx < 0 {
			continue
		}
		status := strings.TrimSpace(rest[:sepIdx])
		title := strings.TrimSpace(rest[sepIdx+2:])
		if title == "" || status == "" {
			continue
		}
		items = append(items, TodoCacheItem{Status: status, Title: title})
	}
	return items
}

// allTodosCompleted returns true when every todo in the cache is marked
// completed. An empty slice returns true (vacuously). Used by submit() to
// decide whether to drop the cache before a new chat turn.
func allTodosCompleted(todos []TodoCacheItem) bool {
	for _, td := range todos {
		if td.Status != "completed" {
			return false
		}
	}
	return true
}

// rightPaneTodoHitTest returns the index in m.todosCache that y hits, or -1.
// Mirrors renderRightPane's vertical structure: title+blank, tokens+blank,
// optional new info sections, then todos, files, now sections.
func (m Model) rightPaneTodoHitTest(y int) int {
	row := m.rightPaneRowAfterStaticSections()
	if len(m.todosCache) == 0 {
		return -1
	}
	row++ // "todos" label
	for i := range m.todosCache {
		if y == row {
			return i
		}
		row++
	}
	return -1
}

// toggleTodoStatus cycles a todo's status: pending -> in_progress -> completed -> pending.
func toggleTodoStatus(status string) string {
	switch status {
	case "pending":
		return "in_progress"
	case "in_progress":
		return "completed"
	default:
		return "pending"
	}
}
