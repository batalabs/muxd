// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"fmt"
	"sort"
	"strings"

	"github.com/batalabs/muxd/internal/domain"
)

// SortedToolParams returns parameter keys in a deterministic order,
// placing the primary param for each tool first.
func SortedToolParams(toolName string, input map[string]any) []string {
	primary := map[string]string{
		"file_read":  "path",
		"file_write": "path",
		"file_edit":  "path",
		"bash":       "command",
		"grep":       "pattern",
		"list_files": "path",
	}

	keys := make([]string, 0, len(input))
	for k := range input {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	// Move primary key to front if it exists.
	if pk, ok := primary[toolName]; ok {
		for i, k := range keys {
			if k == pk {
				keys = append([]string{k}, append(keys[:i], keys[i+1:]...)...)
				break
			}
		}
	}
	return keys
}

// TruncateParam returns a truncated string representation of a tool param.
func TruncateParam(key string, val any) string {
	valStr := fmt.Sprintf("%v", val)
	limit := 50
	switch key {
	case "command":
		limit = 80
	case "path", "old_string", "new_string", "content":
		limit = 200
	}
	if len(valStr) > limit {
		valStr = valStr[:limit] + "..."
	}
	return valStr
}

// FormatToolUse renders a tool_use block as "● Title(args)".
func FormatToolUse(block domain.ContentBlock, width int) string {
	return renderToolHeader(block.ToolName, block.ToolInput, toolDone, 0, width)
}

// ToolResultHeader returns the one-line summary shown under a tool call,
// e.g. "Read 120 lines" or "Found 4 matches".
func ToolResultHeader(toolName, result string) string {
	result = strings.TrimRight(result, "\n")
	switch toolName {
	case "file_read":
		return "Read " + plural(countLines(result), "line")
	case "file_write", "file_edit":
		return firstLine(result)
	case "bash":
		return "Ran · " + plural(countLines(result), "line") + " of output"
	case "grep":
		if result == "No matches found." || result == "" {
			return "No matches"
		}
		n := 0
		for _, line := range strings.Split(result, "\n") {
			if line != "--" && !strings.HasPrefix(line, "...") {
				n++
			}
		}
		if n == 1 {
			return "Found 1 match"
		}
		return fmt.Sprintf("Found %d matches", n)
	case "list_files":
		if result == "No entries found." || result == "" {
			return "Listed 0 entries"
		}
		return fmt.Sprintf("Listed %d entries", countLines(result))
	case "glob":
		return "Found " + plural(countLines(result), "file")
	case "compact_context":
		return "Compacted · " + result
	}
	lines := nonEmptyLines(result)
	switch {
	case len(lines) == 0:
		return "Done"
	case len(lines) == 1:
		return truncateRunes(lines[0], 100)
	default:
		return fmt.Sprintf("%s %s +%d lines", truncateRunes(lines[0], 80), glyphEllipsis, len(lines)-1)
	}
}

func countLines(s string) int {
	if s == "" {
		return 0
	}
	return strings.Count(s, "\n") + 1
}

// FormatToolResult renders the indented result under a tool call:
// "  ⎿  Read 120 lines", a command's first output lines, a diff, or an error.
// maxLines is accepted for compatibility; previews have fixed limits.
func FormatToolResult(toolName, result string, isError bool, width, maxLines int) string {
	_ = maxLines
	inner := max(20, width-len(resultPad))
	return indentResult(toolResultLines(toolName, result, isError, inner))
}

// formatBytes formats a byte count into a human-readable string.
func formatBytes(b int) string {
	switch {
	case b >= 1024*1024:
		return fmt.Sprintf("%.1f MB", float64(b)/(1024*1024))
	case b >= 1024:
		return fmt.Sprintf("%.0f KB", float64(b)/1024)
	default:
		return fmt.Sprintf("%d B", b)
	}
}
