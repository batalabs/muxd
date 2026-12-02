// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package provider

import (
	"strings"
	"testing"
)

func TestParseOpenAISSE_textOnly(t *testing.T) {
	sse := `data: {"choices":[{"index":0,"delta":{"role":"assistant","content":"Hello"}}]}

data: {"choices":[{"index":0,"delta":{"content":" world"}}]}

data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":2}}

data: [DONE]

`
	var deltas []string
	blocks, stop, usage, err := parseOpenAISSE(strings.NewReader(sse), func(s string) {
		deltas = append(deltas, s)
	}, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if stop != "end_turn" {
		t.Errorf("stop = %q, want end_turn", stop)
	}
	if usage.InputTokens != 10 || usage.OutputTokens != 2 {
		t.Errorf("usage = %+v", usage)
	}
	if len(blocks) != 1 || blocks[0].Text != "Hello world" {
		t.Errorf("blocks = %+v", blocks)
	}
	if len(deltas) != 2 || deltas[0] != "Hello" || deltas[1] != " world" {
		t.Errorf("deltas = %v", deltas)
	}
}

func TestParseOpenAISSE_toolCalls(t *testing.T) {
	sse := `data: {"choices":[{"index":0,"delta":{"role":"assistant","content":""}}]}

data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"bash","arguments":""}}]}}]}

data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"cmd\":"}}]}}]}

data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"ls\"}"}}]}}]}

data: {"choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}

data: [DONE]

`
	blocks, stop, _, err := parseOpenAISSE(strings.NewReader(sse), nil, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if stop != "tool_use" {
		t.Errorf("stop = %q, want tool_use", stop)
	}
	if len(blocks) != 1 {
		t.Fatalf("expected 1 tool block, got %d", len(blocks))
	}
	b := blocks[0]
	if b.Type != "tool_use" {
		t.Errorf("type = %q", b.Type)
	}
	if b.ToolUseID != "call_1" {
		t.Errorf("tool_use_id = %q", b.ToolUseID)
	}
	if b.ToolName != "bash" {
		t.Errorf("tool_name = %q", b.ToolName)
	}
	if b.ToolInput["cmd"] != "ls" {
		t.Errorf("tool_input = %v", b.ToolInput)
	}
}

func TestParseOpenAISSE_textAndTools(t *testing.T) {
	sse := `data: {"choices":[{"index":0,"delta":{"content":"thinking..."}}]}

data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"c1","type":"function","function":{"name":"grep","arguments":"{\"q\":\"foo\"}"}}]}}]}

data: {"choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}

data: [DONE]

`
	blocks, _, _, err := parseOpenAISSE(strings.NewReader(sse), nil, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(blocks) != 2 {
		t.Fatalf("expected 2 blocks (text + tool), got %d", len(blocks))
	}
	if blocks[0].Type != "text" || blocks[0].Text != "thinking..." {
		t.Errorf("text block = %+v", blocks[0])
	}
	if blocks[1].Type != "tool_use" || blocks[1].ToolName != "grep" {
		t.Errorf("tool block = %+v", blocks[1])
	}
}

func TestParseOpenAISSE_invalidJSON(t *testing.T) {
	sse := `data: {invalid json}

data: {"choices":[{"index":0,"delta":{"content":"ok"}}]}

data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}

data: [DONE]

`
	blocks, _, _, err := parseOpenAISSE(strings.NewReader(sse), nil, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// Invalid JSON line is skipped; valid content still parsed
	if len(blocks) != 1 || blocks[0].Text != "ok" {
		t.Errorf("blocks = %+v", blocks)
	}
}

func TestParseOpenAISSE_reasoningContent(t *testing.T) {
	sse := `data: {"choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":"Let me think"}}]}

data: {"choices":[{"index":0,"delta":{"reasoning_content":" about this..."}}]}

data: {"choices":[{"index":0,"delta":{"content":"The answer is 42."}}]}

data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":15,"completion_tokens":10}}

data: [DONE]

`
	var deltas []string
	blocks, stop, usage, err := parseOpenAISSE(strings.NewReader(sse), func(s string) {
		deltas = append(deltas, s)
	}, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if stop != "end_turn" {
		t.Errorf("stop = %q, want end_turn", stop)
	}
	if usage.InputTokens != 15 || usage.OutputTokens != 10 {
		t.Errorf("usage = %+v", usage)
	}
	// Should have 2 blocks: thinking + text
	if len(blocks) != 2 {
		t.Fatalf("expected 2 blocks, got %d: %+v", len(blocks), blocks)
	}
	if blocks[0].Type != "thinking" || blocks[0].Text != "Let me think about this..." {
		t.Errorf("thinking block = %+v", blocks[0])
	}
	if blocks[1].Type != "text" || blocks[1].Text != "The answer is 42." {
		t.Errorf("text block = %+v", blocks[1])
	}
	// Only text deltas should be sent via onDelta (not reasoning)
	if len(deltas) != 1 || deltas[0] != "The answer is 42." {
		t.Errorf("deltas = %v, want [\"The answer is 42.\"]", deltas)
	}
}

func TestParseOpenAISSE_emptyStream(t *testing.T) {
	blocks, stop, _, err := parseOpenAISSE(strings.NewReader("data: [DONE]\n\n"), nil, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(blocks) != 0 {
		t.Errorf("expected 0 blocks, got %d", len(blocks))
	}
	if stop != "end_turn" {
		t.Errorf("stop = %q, want end_turn", stop)
	}
}

func TestParseOpenAISSE_nonContiguousToolIndices(t *testing.T) {
	stream := strings.Join([]string{
		`data: {"choices":[{"delta":{"tool_calls":[{"index":1,"id":"call_a","function":{"name":"file_read","arguments":"{\"path\":\"a.go\"}"}}]}}]}`,
		`data: {"choices":[{"delta":{"tool_calls":[{"index":2,"id":"call_b","function":{"name":"file_read","arguments":"{\"path\":\"b.go\"}"}}]}}]}`,
		`data: {"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
		`data: [DONE]`,
		"",
	}, "\n")

	blocks, stop, _, err := parseOpenAISSE(strings.NewReader(stream), nil, nil)
	if err != nil {
		t.Fatalf("parseOpenAISSE: %v", err)
	}
	if stop != "tool_use" {
		t.Errorf("stop = %q, want tool_use", stop)
	}
	var ids []string
	for _, b := range blocks {
		if b.Type == "tool_use" {
			ids = append(ids, b.ToolUseID)
		}
	}
	if strings.Join(ids, ",") != "call_a,call_b" {
		t.Fatalf("tool_use ids = %v, want [call_a call_b]", ids)
	}
}
