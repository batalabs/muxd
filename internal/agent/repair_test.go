// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package agent

import (
	"strings"
	"testing"

	"github.com/batalabs/muxd/internal/domain"
)

func TestRepairDanglingToolUseMessages(t *testing.T) {
	t.Run("drops unmatched tool_use and partial tool_results", func(t *testing.T) {
		msgs := []domain.TranscriptMessage{
			{Role: "user", Content: "run audit"},
			{
				Role: "assistant",
				Blocks: []domain.ContentBlock{
					{Type: "tool_use", ToolUseID: "u1", ToolName: "file_read"},
					{Type: "tool_use", ToolUseID: "u2", ToolName: "file_read"},
				},
			},
			{
				Role: "user",
				Blocks: []domain.ContentBlock{
					{Type: "tool_result", ToolUseID: "u1", ToolName: "file_read", ToolResult: "ok"},
				},
			},
			{Role: "assistant", Content: "Error: canceled"},
		}

		got, changed := repairDanglingToolUseMessages(msgs)
		if !changed {
			t.Fatal("expected changed=true")
		}
		if len(got) != 2 {
			t.Fatalf("expected 2 messages after repair, got %d", len(got))
		}
		if got[0].Role != "user" || got[1].Role != "assistant" {
			t.Fatalf("unexpected repaired sequence: %+v", got)
		}
	})

	t.Run("keeps valid adjacent tool_use/tool_result pair", func(t *testing.T) {
		msgs := []domain.TranscriptMessage{
			{Role: "user", Content: "run"},
			{
				Role: "assistant",
				Blocks: []domain.ContentBlock{
					{Type: "tool_use", ToolUseID: "u1", ToolName: "list_files"},
				},
			},
			{
				Role: "user",
				Blocks: []domain.ContentBlock{
					{Type: "tool_result", ToolUseID: "u1", ToolName: "list_files", ToolResult: "ok"},
				},
			},
		}

		got, changed := repairDanglingToolUseMessages(msgs)
		if changed {
			t.Fatal("expected changed=false")
		}
		if len(got) != len(msgs) {
			t.Fatalf("expected %d messages, got %d", len(msgs), len(got))
		}
	})
}

// assertToolPairing fails the test if any tool_result block does not answer a
// tool_use in the immediately preceding assistant message, which the
// Anthropic API rejects with a 400 on every later request.
func assertToolPairing(t *testing.T, msgs []domain.TranscriptMessage) {
	t.Helper()
	for i, m := range msgs {
		for _, b := range m.Blocks {
			if b.Type != "tool_result" {
				continue
			}
			paired := false
			if i > 0 && msgs[i-1].Role == "assistant" {
				for _, id := range collectToolUseIDs(msgs[i-1].Blocks) {
					if id == b.ToolUseID {
						paired = true
					}
				}
			}
			if !paired {
				t.Fatalf("message %d: tool_result %q has no tool_use in the previous message", i, b.ToolUseID)
			}
		}
	}
}

func TestRepairDanglingToolUseMessages_afterCompaction(t *testing.T) {
	toolRound := func(id string) []domain.TranscriptMessage {
		return []domain.TranscriptMessage{
			{Role: "assistant", Blocks: []domain.ContentBlock{{Type: "tool_use", ToolUseID: id, ToolName: "file_read"}}},
			{Role: "user", Blocks: []domain.ContentBlock{{Type: "tool_result", ToolUseID: id, ToolName: "file_read", ToolResult: "contents of " + id}}},
		}
	}
	msgs := []domain.TranscriptMessage{
		{Role: "user", Content: "refactor the parser"},
		{Role: "assistant", Content: "Starting."},
		{Role: "user", Content: "go on"},
	}
	for _, id := range []string{"t1", "t2", "t3", "t4"} {
		msgs = append(msgs, toolRound(id)...)
	}
	// msgs[6] is the tool_result for t2; its tool_use (msgs[5]) is dropped.
	result := compactMessagesWithTailStart(msgs, 6)
	if !result.DidCompact {
		t.Fatal("expected compaction")
	}

	got, changed := repairDanglingToolUseMessages(result.Messages)
	if !changed {
		t.Fatal("expected repair to change the orphaned tool_result")
	}
	assertToolPairing(t, got)
	if !strings.Contains(got[4].TextContent(), "contents of t2") {
		t.Errorf("orphaned tool output should be kept as text, got %q", got[4].TextContent())
	}
	for i := 1; i < len(got); i++ {
		if got[i].Role == got[i-1].Role {
			t.Errorf("messages %d and %d share role %q", i-1, i, got[i].Role)
		}
	}
}
