// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"strings"
	"testing"

	"github.com/batalabs/muxd/internal/domain"
)

func TestFormatMessageForScrollback(t *testing.T) {
	t.Run("user message", func(t *testing.T) {
		msg := domain.TranscriptMessage{Role: "user", Content: "hello world"}
		got := FormatMessageForScrollback(msg, 80)
		if !strings.Contains(got, "hello world") {
			t.Error("user content should be preserved")
		}
	})

	t.Run("assistant message", func(t *testing.T) {
		msg := domain.TranscriptMessage{Role: "assistant", Content: "**bold** and *italic*"}
		got := FormatMessageForScrollback(msg, 80)
		if strings.Contains(got, "**") {
			t.Error("markdown markers should be processed")
		}
	})

	t.Run("system message", func(t *testing.T) {
		msg := domain.TranscriptMessage{Role: "system", Content: "system info"}
		got := FormatMessageForScrollback(msg, 80)
		if !strings.Contains(got, "system info") {
			t.Error("system content should be preserved")
		}
	})

	t.Run("empty user message", func(t *testing.T) {
		msg := domain.TranscriptMessage{Role: "user", Content: ""}
		got := FormatMessageForScrollback(msg, 80)
		if got == "" {
			t.Error("should at least show icon")
		}
	})
}

func TestFormatBlockMessage(t *testing.T) {
	t.Run("plain message falls through", func(t *testing.T) {
		msg := domain.TranscriptMessage{Role: "assistant", Content: "hello"}
		got := FormatBlockMessage(msg, 80)
		if !strings.Contains(got, "hello") {
			t.Error("plain message should render content")
		}
	})

	t.Run("assistant with text blocks", func(t *testing.T) {
		msg := domain.TranscriptMessage{
			Role: "assistant",
			Blocks: []domain.ContentBlock{
				{Type: "text", Text: "some text"},
			},
		}
		got := FormatBlockMessage(msg, 80)
		if !strings.Contains(got, "some text") {
			t.Error("text block should render")
		}
	})

	t.Run("assistant with tool_use block", func(t *testing.T) {
		msg := domain.TranscriptMessage{
			Role: "assistant",
			Blocks: []domain.ContentBlock{
				{Type: "tool_use", ToolName: "bash", ToolInput: map[string]any{"command": "ls"}},
			},
		}
		got := FormatBlockMessage(msg, 80)
		if !strings.Contains(got, "Bash(ls)") {
			t.Error("tool_use block should show the tool title and command")
		}
	})

	t.Run("user with tool_result block", func(t *testing.T) {
		msg := domain.TranscriptMessage{
			Role: "user",
			Blocks: []domain.ContentBlock{
				{Type: "tool_result", ToolName: "bash", ToolResult: "ok"},
			},
		}
		got := FormatBlockMessage(msg, 80)
		if !strings.Contains(got, glyphResult) || !strings.Contains(got, "ok") {
			t.Error("tool_result should show what the tool did")
		}
	})

	t.Run("assistant with empty text blocks", func(t *testing.T) {
		msg := domain.TranscriptMessage{
			Role: "assistant",
			Blocks: []domain.ContentBlock{
				{Type: "text", Text: "   "},
			},
		}
		got := FormatBlockMessage(msg, 80)
		if !strings.Contains(got, "(no text)") {
			t.Error("all-empty text blocks should show (no text)")
		}
	})
}
