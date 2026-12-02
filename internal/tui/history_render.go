// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"strings"

	"github.com/batalabs/muxd/internal/domain"
)

// historyLines renders a resumed transcript. Each tool call is drawn with its
// result directly underneath, the way it looked live, so tool results stored
// in the following user message are folded into the assistant's call.
func historyLines(msgs []domain.TranscriptMessage, width int) []string {
	var lines []string
	for i := 0; i < len(msgs); i++ {
		msg := sanitizeMessage(msgs[i])
		if msg.Role == "system" {
			continue
		}
		if msg.Role != "assistant" || !hasToolUse(msg) {
			lines = append(lines, FormatBlockMessage(msg, width))
			continue
		}
		var results []domain.ContentBlock
		if i+1 < len(msgs) && isToolResultMessage(msgs[i+1]) {
			results = sanitizeMessage(msgs[i+1]).Blocks
			i++
		}
		lines = append(lines, renderAssistantWithResults(msg, results, width))
	}
	return lines
}

func hasToolUse(msg domain.TranscriptMessage) bool {
	for _, b := range msg.Blocks {
		if b.Type == "tool_use" {
			return true
		}
	}
	return false
}

func isToolResultMessage(msg domain.TranscriptMessage) bool {
	if msg.Role != "user" || len(msg.Blocks) == 0 {
		return false
	}
	for _, b := range msg.Blocks {
		if b.Type != "tool_result" {
			return false
		}
	}
	return true
}

// renderAssistantWithResults renders text blocks normally and pairs each
// tool_use with its result (by ID when present, otherwise by position),
// summarising consecutive calls as tool groups like the live view does.
func renderAssistantWithResults(msg domain.TranscriptMessage, results []domain.ContentBlock, width int) string {
	used := make([]bool, len(results))
	var parts []string
	var group toolGroup
	flush := func() {
		if len(group.calls) > 0 {
			parts = append(parts, renderToolGroup(group, max(24, width-2)))
			group = toolGroup{}
		}
	}
	pos := 0
	for _, b := range msg.Blocks {
		if b.Type != "tool_use" {
			text := FormatBlockMessage(domain.TranscriptMessage{Role: "assistant", Blocks: []domain.ContentBlock{b}}, width)
			if strings.TrimSpace(text) != "" && !strings.Contains(text, "(no text)") {
				flush()
				parts = append(parts, text)
			}
			continue
		}
		c := toolCall{name: b.ToolName, input: b.ToolInput}
		if idx := matchToolResult(b, results, used, &pos); idx >= 0 {
			used[idx] = true
			c.result, c.isError = results[idx].ToolResult, results[idx].IsError
		}
		kind := groupKindOf(c.name)
		if !group.mergeable(kind) {
			flush()
			group.kind = kind
		}
		group.calls = append(group.calls, c)
	}
	flush()
	return strings.Join(parts, "\n\n")
}

func matchToolResult(use domain.ContentBlock, results []domain.ContentBlock, used []bool, pos *int) int {
	if use.ToolUseID != "" {
		for i, r := range results {
			if !used[i] && r.ToolUseID == use.ToolUseID {
				return i
			}
		}
	}
	for *pos < len(results) && used[*pos] {
		*pos++
	}
	if *pos < len(results) {
		*pos++
		return *pos - 1
	}
	return -1
}
