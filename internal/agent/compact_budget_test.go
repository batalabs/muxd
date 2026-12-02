// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package agent

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/batalabs/muxd/internal/config"
	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/provider"
)

func TestContextWindowFor(t *testing.T) {
	cases := []struct {
		name    string
		pricing map[string]domain.ModelPricing
		model   string
		want    int
	}{
		{
			name:    "returns context window from pricing",
			pricing: map[string]domain.ModelPricing{"claude-sonnet": {ContextWindow: 200000}},
			model:   "claude-sonnet",
			want:    200000,
		},
		{
			name:    "returns default for missing model",
			pricing: map[string]domain.ModelPricing{},
			model:   "unknown",
			want:    128000,
		},
		{
			name:    "returns default when context window is zero",
			pricing: map[string]domain.ModelPricing{"mymodel": {ContextWindow: 0}},
			model:   "mymodel",
			want:    128000,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := contextWindowFor(tc.pricing, tc.model)
			if got != tc.want {
				t.Errorf("contextWindowFor() = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestEstimateMessageTokens(t *testing.T) {
	cases := []struct {
		name string
		msg  domain.TranscriptMessage
		want int
	}{
		{
			name: "simple string content",
			msg:  domain.TranscriptMessage{Role: "user", Content: "hello world"}, // 11 chars / 4 = 2
			want: 2,
		},
		{
			name: "empty message",
			msg:  domain.TranscriptMessage{Role: "assistant", Content: ""},
			want: 0,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := estimateMessageTokens(tc.msg)
			if got != tc.want {
				t.Errorf("estimateMessageTokens() = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestTailStartByTokenBudget(t *testing.T) {
	msgs := []domain.TranscriptMessage{
		{Role: "user", Content: "hello"},      // 1 token (5/4=1)
		{Role: "assistant", Content: "world"}, // 1 token (5/4=1)
		{Role: "user", Content: "foo"},        // 0 tokens (3/4=0)
	}
	cases := []struct {
		name        string
		tokenBudget int
		want        int // expected start index
	}{
		{
			name:        "budget covers all",
			tokenBudget: 100,
			want:        0,
		},
		{
			name:        "budget covers last message only",
			tokenBudget: 1,
			want:        2,
		},
		{
			name:        "zero budget returns last message",
			tokenBudget: 0,
			want:        2,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := tailStartByTokenBudget(msgs, tc.tokenBudget)
			if got != tc.want {
				t.Errorf("tailStartByTokenBudget() = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestCompactionThresholds(t *testing.T) {
	cases := []struct {
		name          string
		prefs         config.Preferences
		contextWindow int
		wantTier1     int
		wantTier3     int
	}{
		{
			name:          "default percentages",
			prefs:         config.Preferences{Tier1Percent: 0.65, Tier3Percent: 0.85},
			contextWindow: 200000,
			wantTier1:     130000,
			wantTier3:     170000,
		},
		{
			name:          "zero percents use defaults",
			prefs:         config.Preferences{Tier1Percent: 0.0, Tier3Percent: 0.0},
			contextWindow: 128000,
			wantTier1:     83200,  // 128000 * 0.65
			wantTier3:     108800, // 128000 * 0.85
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t1, t3 := compactionThresholds(tc.prefs, tc.contextWindow)
			if t1 != tc.wantTier1 {
				t.Errorf("tier1 = %d, want %d", t1, tc.wantTier1)
			}
			if t3 != tc.wantTier3 {
				t.Errorf("tier3 = %d, want %d", t3, tc.wantTier3)
			}
		})
	}
}

func TestCompactIfNeeded(t *testing.T) {
	t.Run("no compaction below threshold", func(t *testing.T) {
		svc := &Service{
			apiKey:          "fake",
			modelID:         "fake",
			lastInputTokens: 1000, // well below threshold
			messages: []domain.TranscriptMessage{
				{Role: "user", Content: "hello"},
				{Role: "assistant", Content: "hi"},
			},
		}

		var events []Event
		svc.compactIfNeeded(func(evt Event) {
			events = append(events, evt)
		})

		if len(events) != 0 {
			t.Errorf("expected no events, got %d", len(events))
		}
		if len(svc.messages) != 2 {
			t.Errorf("expected messages unchanged, got %d", len(svc.messages))
		}
	})

	t.Run("compacts and emits event above threshold", func(t *testing.T) {
		// Set up fake server for the summary call
		server := fakeSSEServer(t, []domain.ContentBlock{
			{Type: "text", Text: "## Topics\n- Greeting exchange"},
		}, "end_turn", 10, 5)
		defer server.Close()

		origURL := provider.TestAPIURL
		provider.TestAPIURL = server.URL
		defer func() { provider.TestAPIURL = origURL }()

		// Build a long conversation with substantial content so that
		// tailStartByTokenBudget returns a non-zero index even with a small tail
		// budget. Each message is ~500 tokens (2000 chars / 4).
		chunk := strings.Repeat("x", 2000)
		var msgs []domain.TranscriptMessage
		msgs = append(msgs, domain.TranscriptMessage{Role: "user", Content: "first question " + chunk})
		msgs = append(msgs, domain.TranscriptMessage{Role: "assistant", Content: "first answer " + chunk})
		for i := 0; i < 30; i++ {
			if i%2 == 0 {
				msgs = append(msgs, domain.TranscriptMessage{Role: "user", Content: fmt.Sprintf("q%d ", i) + chunk})
			} else {
				msgs = append(msgs, domain.TranscriptMessage{Role: "assistant", Content: fmt.Sprintf("a%d ", i) + chunk})
			}
		}

		svc := &Service{
			apiKey:          "fake",
			modelID:         "fake",
			prov:            &testAnthropicProvider{},
			runCtx:          context.Background(),
			lastInputTokens: 200000, // well above any dynamic threshold
			messages:        msgs,
			tier1Applied:    true,
			prefs: config.Preferences{
				Tier1Percent:     0.65,
				Tier3Percent:     0.85,
				TailTokenPercent: 0.05, // tight budget: ~6400 tokens (~13 messages)
			},
		}

		var events []Event
		svc.compactIfNeeded(func(evt Event) {
			events = append(events, evt)
		})

		// Should have emitted EventCompacted
		var gotCompacted bool
		for _, evt := range events {
			if evt.Kind == EventCompacted {
				gotCompacted = true
			}
		}
		if !gotCompacted {
			t.Error("expected EventCompacted event")
		}

		// Messages should be compacted
		if len(svc.messages) >= len(msgs) {
			t.Errorf("expected fewer messages after compaction, got %d (was %d)", len(svc.messages), len(msgs))
		}

		// lastInputTokens should be reset
		if svc.lastInputTokens != 0 {
			t.Errorf("expected lastInputTokens=0, got %d", svc.lastInputTokens)
		}

		// The placeholder should have been replaced with LLM summary
		foundSummary := false
		for _, m := range svc.messages {
			if strings.Contains(m.Content, "[Conversation summary]") {
				foundSummary = true
				break
			}
		}
		if !foundSummary {
			t.Error("expected LLM summary to replace placeholder in messages")
		}
	})
}

func TestCompressTier1(t *testing.T) {
	t.Run("compresses long tool results before tailStart", func(t *testing.T) {
		longResult := make([]byte, 300)
		for i := range longResult {
			longResult[i] = 'x'
		}

		msgs := []domain.TranscriptMessage{
			{Role: "user", Content: "do something"},
			{
				Role: "assistant",
				Blocks: []domain.ContentBlock{
					{Type: "tool_use", ToolUseID: "u1", ToolName: "bash"},
				},
			},
			{
				Role: "user",
				Blocks: []domain.ContentBlock{
					{Type: "tool_result", ToolUseID: "u1", ToolName: "bash", ToolResult: string(longResult)},
				},
			},
			{Role: "assistant", Content: "done"},
		}

		tailStart := 3 // last "done" message is in tail
		got := compressTier1(msgs, tailStart)

		if len(got) != len(msgs) {
			t.Fatalf("expected same number of messages, got %d", len(got))
		}

		// The tool_result block in msg[2] (before tailStart) must be summarized
		block := got[2].Blocks[0]
		if len(block.ToolResult) >= 200 {
			t.Errorf("expected tool result compressed, got len=%d: %q", len(block.ToolResult), block.ToolResult)
		}
		if block.ToolResult == string(longResult) {
			t.Error("expected tool result to be replaced with summary, not original")
		}
	})

	t.Run("does not compress short tool results", func(t *testing.T) {
		shortResult := "short output"
		msgs := []domain.TranscriptMessage{
			{Role: "user", Content: "do something"},
			{
				Role: "user",
				Blocks: []domain.ContentBlock{
					{Type: "tool_result", ToolUseID: "u1", ToolName: "bash", ToolResult: shortResult},
				},
			},
			{Role: "assistant", Content: "done"},
		}

		tailStart := 2
		got := compressTier1(msgs, tailStart)

		block := got[1].Blocks[0]
		if block.ToolResult != shortResult {
			t.Errorf("expected short tool result unchanged, got %q", block.ToolResult)
		}
	})

	t.Run("does not mutate original slice", func(t *testing.T) {
		longResult := make([]byte, 300)
		for i := range longResult {
			longResult[i] = 'y'
		}

		msgs := []domain.TranscriptMessage{
			{
				Role: "user",
				Blocks: []domain.ContentBlock{
					{Type: "tool_result", ToolUseID: "u1", ToolName: "file_read", ToolResult: string(longResult)},
				},
			},
			{Role: "assistant", Content: "ok"},
		}

		original := make([]domain.TranscriptMessage, len(msgs))
		copy(original, msgs)
		// Deep copy blocks
		origBlocks := make([]domain.ContentBlock, len(msgs[0].Blocks))
		copy(origBlocks, msgs[0].Blocks)
		originalBlockResult := origBlocks[0].ToolResult

		tailStart := 1
		compressTier1(msgs, tailStart)

		// Original must be unchanged
		if msgs[0].Blocks[0].ToolResult != originalBlockResult {
			t.Error("compressTier1 mutated the original message slice")
		}
	})
}

func TestCompressTier1_preservesTail(t *testing.T) {
	t.Run("tool result in tail stays full", func(t *testing.T) {
		longResult := make([]byte, 300)
		for i := range longResult {
			longResult[i] = 'z'
		}

		msgs := []domain.TranscriptMessage{
			{Role: "user", Content: "first"},
			{Role: "assistant", Content: "second"},
			// tailStart = 2: everything from here is tail
			{
				Role: "user",
				Blocks: []domain.ContentBlock{
					{Type: "tool_result", ToolUseID: "u1", ToolName: "bash", ToolResult: string(longResult)},
				},
			},
		}

		tailStart := 2
		got := compressTier1(msgs, tailStart)

		block := got[2].Blocks[0]
		if block.ToolResult != string(longResult) {
			t.Errorf("expected tail tool result to be preserved, got len=%d", len(block.ToolResult))
		}
	})

	t.Run("tailStart=0 preserves all messages", func(t *testing.T) {
		longResult := make([]byte, 300)
		for i := range longResult {
			longResult[i] = 'w'
		}

		msgs := []domain.TranscriptMessage{
			{
				Role: "user",
				Blocks: []domain.ContentBlock{
					{Type: "tool_result", ToolUseID: "u1", ToolName: "bash", ToolResult: string(longResult)},
				},
			},
		}

		got := compressTier1(msgs, 0)

		block := got[0].Blocks[0]
		if block.ToolResult != string(longResult) {
			t.Errorf("expected all preserved when tailStart=0, got %q", block.ToolResult)
		}
	})
}
