// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package provider

import (
	"strings"
	"testing"
)

func TestParseAnthropicSSE_redactedThinking(t *testing.T) {
	stream := strings.Join([]string{
		`data: {"type":"message_start","message":{"usage":{"input_tokens":5}}}`,
		`data: {"type":"content_block_start","index":0,"content_block":{"type":"redacted_thinking","data":"EmwKAhgBEgy3va3pzix"}}`,
		`data: {"type":"content_block_stop","index":0}`,
		`data: {"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}`,
		`data: {"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"hi"}}`,
		`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":3}}`,
		"",
	}, "\n")

	blocks, stop, _, _, err := parseAnthropicSSE(strings.NewReader(stream), nil, nil)
	if err != nil {
		t.Fatalf("parseAnthropicSSE: %v", err)
	}
	if stop != "end_turn" {
		t.Errorf("stop = %q, want end_turn", stop)
	}
	if len(blocks) != 2 || blocks[0].Type != "redacted_thinking" {
		t.Fatalf("unexpected blocks: %+v", blocks)
	}
	// The opaque payload must survive so it can be sent back to the API.
	if blocks[0].Text != "EmwKAhgBEgy3va3pzix" {
		t.Errorf("redacted_thinking data = %q, want the payload from content_block_start", blocks[0].Text)
	}
}
