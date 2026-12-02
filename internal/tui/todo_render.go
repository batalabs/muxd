// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

// renderTodoLines draws the agent's todo list as a checklist: open items
// "☐", the item in progress "◐" in the accent, and finished ones "☒" dimmed
// and struck through.
func renderTodoLines(items []TodoCacheItem, width int) []string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		title := truncateRunes(it.Title, max(10, width-2))
		switch it.Status {
		case "completed", "done":
			out = append(out, dimStyle.Render(glyphTodoDone+" ")+todoDoneStyle.Render(title))
		case "in_progress":
			out = append(out, todoNowStyle.Render(glyphTodoNow+" "+title))
		default:
			out = append(out, todoOpenStyle.Render(glyphTodo+" "+title))
		}
	}
	return out
}
