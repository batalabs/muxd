// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package agent

import (
	"fmt"

	"github.com/batalabs/muxd/internal/domain"
)

// repairDanglingToolUseMessages makes the history valid for the API: it drops
// assistant tool_use messages whose results are missing or partial, and turns
// tool_result blocks that no longer follow their tool_use into text.
func repairDanglingToolUseMessages(msgs []domain.TranscriptMessage) ([]domain.TranscriptMessage, bool) {
	out := make([]domain.TranscriptMessage, 0, len(msgs))
	changed := false

	for i := 0; i < len(msgs); i++ {
		cur := msgs[i]
		if cur.Role == "user" && cur.HasBlocks() {
			// Compaction can cut between a tool_use and its tool_result,
			// leaving a result the API rejects; keep its output as text.
			var prev *domain.TranscriptMessage
			if len(out) > 0 {
				prev = &out[len(out)-1]
			}
			if detached, ok := detachOrphanToolResults(cur, prev); ok {
				cur = detached
				changed = true
			}
		}
		if cur.Role != "assistant" || !cur.HasBlocks() {
			out = append(out, cur)
			continue
		}

		toolUseIDs := collectToolUseIDs(cur.Blocks)
		if len(toolUseIDs) == 0 {
			out = append(out, cur)
			continue
		}

		// Anthropic requires tool_result blocks in the immediate next user message.
		if i+1 >= len(msgs) {
			changed = true
			continue
		}
		next := msgs[i+1]
		if next.Role != "user" || !next.HasBlocks() {
			changed = true
			continue
		}

		resultIDs, hasToolResults := collectToolResultIDs(next.Blocks)
		allMatched := true
		for _, id := range toolUseIDs {
			if !resultIDs[id] {
				allMatched = false
				break
			}
		}
		if !allMatched {
			changed = true
			// Drop the adjacent user tool_result message too, since it's partial.
			if hasToolResults {
				i++
			}
			continue
		}

		out = append(out, cur)
	}

	return out, changed
}

func collectToolUseIDs(blocks []domain.ContentBlock) []string {
	var ids []string
	for _, b := range blocks {
		if b.Type == "tool_use" && b.ToolUseID != "" {
			ids = append(ids, b.ToolUseID)
		}
	}
	return ids
}

func collectToolResultIDs(blocks []domain.ContentBlock) (map[string]bool, bool) {
	ids := map[string]bool{}
	hasToolResults := false
	for _, b := range blocks {
		if b.Type == "tool_result" {
			hasToolResults = true
			if b.ToolUseID != "" {
				ids[b.ToolUseID] = true
			}
		}
	}
	return ids, hasToolResults
}

// detachOrphanToolResults converts tool_result blocks in m that do not answer a
// tool_use in prev into text blocks. It returns ok=false when m needs no change.
// The input message's block slice is never modified.
func detachOrphanToolResults(m domain.TranscriptMessage, prev *domain.TranscriptMessage) (domain.TranscriptMessage, bool) {
	valid := map[string]bool{}
	if prev != nil && prev.Role == "assistant" {
		for _, id := range collectToolUseIDs(prev.Blocks) {
			valid[id] = true
		}
	}
	blocks := make([]domain.ContentBlock, len(m.Blocks))
	changed := false
	for i, b := range m.Blocks {
		if b.Type == "tool_result" && !valid[b.ToolUseID] {
			name := b.ToolName
			if name == "" {
				name = "tool"
			}
			b = domain.ContentBlock{Type: "text", Text: fmt.Sprintf("[earlier %s result]\n%s", name, b.ToolResult)}
			changed = true
		}
		blocks[i] = b
	}
	if !changed {
		return m, false
	}
	m.Blocks = blocks
	return m, true
}
