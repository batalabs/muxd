// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/batalabs/muxd/internal/domain"
)

func TestAnthropicStream_CancelIsReportedAsCancellation(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":5}}}\n\n")
		fmt.Fprint(w, "data: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\"}}\n\n")
		fmt.Fprint(w, "data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"partial\"}}\n\n")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer ts.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	blocks, stop, _, _, err := anthropicStreamWithURL(ctx, ts.URL, "key", "claude-haiku-4-5", nil, nil, "", func(string) { cancel() }, "", 0, nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v (stop=%q, blocks=%d), want context.Canceled", err, stop, len(blocks))
	}
	if stop != "" {
		t.Errorf("stop = %q, want empty for a canceled stream", stop)
	}
}

// sseLine formats one SSE data line, optionally without the space after the colon.
func sseLine(payload string, space bool) string {
	if space {
		return "data: " + payload + "\n\n"
	}
	return "data:" + payload + "\n\n"
}

func anthropicTextStream(text string, space bool) string {
	delta, _ := json.Marshal(map[string]any{
		"type": "content_block_delta", "index": 0,
		"delta": map[string]any{"type": "text_delta", "text": text},
	})
	return sseLine(`{"type":"message_start","message":{"usage":{"input_tokens":5}}}`, space) +
		sseLine(`{"type":"content_block_start","index":0,"content_block":{"type":"text"}}`, space) +
		sseLine(string(delta), space) +
		sseLine(`{"type":"message_delta","usage":{"output_tokens":3},"delta":{"stop_reason":"end_turn"}}`, space)
}

func openAITextStream(text string, space bool) string {
	delta, _ := json.Marshal(map[string]any{
		"choices": []any{map[string]any{"index": 0, "delta": map[string]any{"content": text}}},
	})
	return sseLine(string(delta), space) +
		sseLine(`{"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`, space) +
		sseLine("[DONE]", space)
}

func TestSSEParsers_LineFormats(t *testing.T) {
	long := strings.Repeat("a", 2<<20) // 2 MB, over the old 1 MB line cap
	tests := []struct {
		name  string
		text  string
		space bool
	}{
		{"line longer than 1 MB", long, true},
		{"data: without a space", "hello", false},
	}
	for _, tc := range tests {
		t.Run("anthropic "+tc.name, func(t *testing.T) {
			blocks, stop, _, _, err := parseAnthropicSSE(strings.NewReader(anthropicTextStream(tc.text, tc.space)), nil, nil)
			if err != nil {
				t.Fatalf("err = %v", err)
			}
			if stop != "end_turn" || len(blocks) != 1 || blocks[0].Text != tc.text {
				t.Fatalf("stop = %q, blocks = %d, text len = %d", stop, len(blocks), textLen(blocks))
			}
		})
		t.Run("openai "+tc.name, func(t *testing.T) {
			blocks, stop, _, err := parseOpenAISSE(strings.NewReader(openAITextStream(tc.text, tc.space)), nil, nil)
			if err != nil {
				t.Fatalf("err = %v", err)
			}
			if stop != "end_turn" || len(blocks) != 1 || blocks[0].Text != tc.text {
				t.Fatalf("stop = %q, blocks = %d, text len = %d", stop, len(blocks), textLen(blocks))
			}
		})
	}
}

func textLen(blocks []domain.ContentBlock) int {
	if len(blocks) == 0 {
		return 0
	}
	return len(blocks[0].Text)
}

func TestParseOpenAISSE_MissingFinishReason(t *testing.T) {
	tests := []struct {
		name    string
		stream  string
		wantErr bool
	}{
		{
			name: "truncated tool call is incomplete",
			stream: `data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"/tm"}}]}}]}

`,
			wantErr: true,
		},
		{
			name: "text cut off without [DONE] is incomplete",
			stream: `data: {"choices":[{"index":0,"delta":{"content":"Hel"}}]}

`,
			wantErr: true,
		},
		{
			name: "text ending with [DONE] stays an end_turn",
			stream: `data: {"choices":[{"index":0,"delta":{"content":"Hello"}}]}

data: [DONE]

`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			blocks, stop, _, err := parseOpenAISSE(strings.NewReader(tc.stream), nil, nil)
			if tc.wantErr {
				if !errors.Is(err, ErrIncompleteStream) {
					t.Fatalf("err = %v (stop=%q blocks=%+v), want ErrIncompleteStream", err, stop, blocks)
				}
				return
			}
			if err != nil || stop != "end_turn" {
				t.Fatalf("err = %v, stop = %q", err, stop)
			}
		})
	}
}

func TestOllamaProvider_GeneratedToolIDsAreUnique(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-ndjson")
		fmt.Fprintln(w, `{"message":{"tool_calls":[{"function":{"name":"a","arguments":{}}},{"function":{"name":"b","arguments":{}}}]},"done":true}`)
	}))
	defer ts.Close()
	prev := ollamaBaseURL
	SetOllamaBaseURL(ts.URL)
	t.Cleanup(func() { SetOllamaBaseURL(prev) })

	p := &OllamaProvider{}
	seen := map[string]bool{}
	for turn := 0; turn < 2; turn++ {
		blocks, _, _, err := p.StreamMessage(context.Background(), "", "qwen3:8b", nil, []ToolSpec{{Name: "a"}, {Name: "b"}}, "", StreamCallbacks{})
		if err != nil {
			t.Fatal(err)
		}
		for _, b := range blocks {
			if b.ToolUseID == "" || seen[b.ToolUseID] {
				t.Fatalf("turn %d: tool ID %q is empty or repeats an earlier one (%v)", turn, b.ToolUseID, seen)
			}
			seen[b.ToolUseID] = true
		}
	}
}

func TestBuildMessages_TruncatesToolResultOnRuneBoundary(t *testing.T) {
	// The 10000-byte cut lands inside the two-byte "é".
	result := strings.Repeat("a", 9999) + strings.Repeat("é", 10)
	history := []domain.TranscriptMessage{
		{Role: "assistant", Blocks: []domain.ContentBlock{{Type: "tool_use", ToolUseID: "t1", ToolName: "bash"}}},
		{Role: "user", Blocks: []domain.ContentBlock{{Type: "tool_result", ToolUseID: "t1", ToolResult: result}}},
	}

	t.Run("anthropic", func(t *testing.T) {
		msgs := buildAnthropicMessages(history)
		var blocks []struct {
			Content *string `json:"content"`
		}
		if err := json.Unmarshal(msgs[1].Content, &blocks); err != nil {
			t.Fatal(err)
		}
		assertCleanTruncation(t, *blocks[0].Content)
	})
	t.Run("openai", func(t *testing.T) {
		msgs := buildOpenAIMessages(history, "")
		var content string
		if err := json.Unmarshal(msgs[len(msgs)-1].Content, &content); err != nil {
			t.Fatal(err)
		}
		assertCleanTruncation(t, content)
	})
}

func assertCleanTruncation(t *testing.T, content string) {
	t.Helper()
	if !utf8.ValidString(content) || strings.ContainsRune(content, utf8.RuneError) {
		t.Fatalf("truncated content holds a broken character: %q", content[9990:min(len(content), 10010)])
	}
	if !strings.HasSuffix(content, "(truncated for context)") {
		t.Fatalf("content was not truncated")
	}
}

func TestModelCostUsage(t *testing.T) {
	prev := PricingMap
	t.Cleanup(func() { PricingMap = prev })
	PricingMap = map[string]domain.ModelPricing{
		"plain":  {InputPerMillion: 10, OutputPerMillion: 20},
		"priced": {InputPerMillion: 10, OutputPerMillion: 20, CacheWritePerMillion: 15, CacheReadPerMillion: 2},
	}
	tests := []struct {
		name  string
		model string
		usage Usage
		want  float64
	}{
		{"input and output only", "plain", Usage{InputTokens: 1_000_000, OutputTokens: 1_000_000}, 30},
		{"default cache multipliers", "plain", Usage{CacheCreationInputTokens: 1_000_000, CacheReadInputTokens: 1_000_000}, 12.5 + 1},
		{"pricing map cache prices", "priced", Usage{CacheCreationInputTokens: 1_000_000, CacheReadInputTokens: 1_000_000}, 15 + 2},
		{"unknown model", "nope", Usage{InputTokens: 1_000_000}, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := ModelCostUsage(tc.model, tc.usage); math.Abs(got-tc.want) > 1e-9 {
				t.Errorf("ModelCostUsage = %v, want %v", got, tc.want)
			}
		})
	}
}
