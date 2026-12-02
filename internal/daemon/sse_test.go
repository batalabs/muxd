// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package daemon

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestParseSSEEvent_delta(t *testing.T) {
	evt := ParseSSEEvent("delta", `{"text":"Hello, world!"}`)
	if evt.Type != "delta" {
		t.Errorf("Type = %q, want %q", evt.Type, "delta")
	}
	if evt.DeltaText != "Hello, world!" {
		t.Errorf("DeltaText = %q, want %q", evt.DeltaText, "Hello, world!")
	}
}

func TestParseSSEEvent_tool_start(t *testing.T) {
	evt := ParseSSEEvent("tool_start", `{"tool_use_id":"tu_abc123","tool_name":"file_read"}`)
	if evt.Type != "tool_start" {
		t.Errorf("Type = %q, want %q", evt.Type, "tool_start")
	}
	if evt.ToolUseID != "tu_abc123" {
		t.Errorf("ToolUseID = %q, want %q", evt.ToolUseID, "tu_abc123")
	}
	if evt.ToolName != "file_read" {
		t.Errorf("ToolName = %q, want %q", evt.ToolName, "file_read")
	}
}

func TestParseSSEEvent_tool_done(t *testing.T) {
	tests := []struct {
		name        string
		data        string
		wantResult  string
		wantIsError bool
	}{
		{
			name:        "success result",
			data:        `{"tool_use_id":"t1","tool_name":"bash","result":"file contents here","is_error":false}`,
			wantResult:  "file contents here",
			wantIsError: false,
		},
		{
			name:        "error result",
			data:        `{"tool_use_id":"t1","tool_name":"bash","result":"command failed","is_error":true}`,
			wantResult:  "command failed",
			wantIsError: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			evt := ParseSSEEvent("tool_done", tt.data)
			if evt.Type != "tool_done" {
				t.Errorf("Type = %q, want %q", evt.Type, "tool_done")
			}
			if evt.ToolResult != tt.wantResult {
				t.Errorf("ToolResult = %q, want %q", evt.ToolResult, tt.wantResult)
			}
			if evt.ToolIsError != tt.wantIsError {
				t.Errorf("ToolIsError = %v, want %v", evt.ToolIsError, tt.wantIsError)
			}
		})
	}
}

func TestParseSSEEvent_stream_done(t *testing.T) {
	evt := ParseSSEEvent("stream_done", `{"input_tokens":500,"output_tokens":200,"cache_creation_input_tokens":30,"cache_read_input_tokens":150,"stop_reason":"end_turn"}`)
	if evt.Type != "stream_done" {
		t.Errorf("Type = %q, want %q", evt.Type, "stream_done")
	}
	if evt.InputTokens != 500 {
		t.Errorf("InputTokens = %d, want 500", evt.InputTokens)
	}
	if evt.OutputTokens != 200 {
		t.Errorf("OutputTokens = %d, want 200", evt.OutputTokens)
	}
	if evt.CacheCreationInputTokens != 30 {
		t.Errorf("CacheCreationInputTokens = %d, want 30", evt.CacheCreationInputTokens)
	}
	if evt.CacheReadInputTokens != 150 {
		t.Errorf("CacheReadInputTokens = %d, want 150", evt.CacheReadInputTokens)
	}
	if evt.StopReason != "end_turn" {
		t.Errorf("StopReason = %q, want %q", evt.StopReason, "end_turn")
	}
}

func TestParseSSEEvent_ask_user(t *testing.T) {
	evt := ParseSSEEvent("ask_user", `{"ask_id":"ask_xyz","prompt":"Allow file write to main.go?"}`)
	if evt.Type != "ask_user" {
		t.Errorf("Type = %q, want %q", evt.Type, "ask_user")
	}
	if evt.AskID != "ask_xyz" {
		t.Errorf("AskID = %q, want %q", evt.AskID, "ask_xyz")
	}
	if evt.AskPrompt != "Allow file write to main.go?" {
		t.Errorf("AskPrompt = %q, want %q", evt.AskPrompt, "Allow file write to main.go?")
	}
}

func TestParseSSEEvent_error(t *testing.T) {
	evt := ParseSSEEvent("error", `{"error":"rate limit exceeded"}`)
	if evt.Type != "error" {
		t.Errorf("Type = %q, want %q", evt.Type, "error")
	}
	if evt.ErrorMsg != "rate limit exceeded" {
		t.Errorf("ErrorMsg = %q, want %q", evt.ErrorMsg, "rate limit exceeded")
	}
}

func TestParseSSEStream_toleratesUnexpectedEOFAfterCompletion(t *testing.T) {
	input := "" +
		"event: stream_done\ndata: {\"input_tokens\":1,\"output_tokens\":1,\"stop_reason\":\"end_turn\"}\n\n" +
		"event: turn_done\ndata: {\"stop_reason\":\"end_turn\"}\n\n"

	r := &unexpectedEOFReader{buf: bytes.NewBufferString(input)}
	var events []SSEEvent
	err := ParseSSEStream(r, func(evt SSEEvent) {
		events = append(events, evt)
	})
	if err != nil {
		t.Fatalf("expected nil error, got: %v", err)
	}
	if len(events) != 2 {
		t.Fatalf("expected 2 events, got %d", len(events))
	}
}

func TestParseSSEStream_unexpectedEOFBeforeCompletionReturnsError(t *testing.T) {
	input := "event: delta\ndata: {\"text\":\"partial\"}\n\n"
	r := &unexpectedEOFReader{buf: bytes.NewBufferString(input)}
	err := ParseSSEStream(r, func(SSEEvent) {})
	if err == nil {
		t.Fatal("expected error")
	}
}

type unexpectedEOFReader struct {
	buf *bytes.Buffer
}

func (r *unexpectedEOFReader) Read(p []byte) (int, error) {
	if r.buf.Len() > 0 {
		return r.buf.Read(p)
	}
	return 0, io.ErrUnexpectedEOF
}

func TestParseSSEEvent_titled(t *testing.T) {
	evt := ParseSSEEvent("titled", `{"title":"My Session","tags":"go,test","model":"claude-sonnet-4-20250514"}`)
	if evt.Type != "titled" {
		t.Errorf("Type = %q, want %q", evt.Type, "titled")
	}
	if evt.Title != "My Session" {
		t.Errorf("Title = %q, want %q", evt.Title, "My Session")
	}
	if evt.Tags != "go,test" {
		t.Errorf("Tags = %q, want %q", evt.Tags, "go,test")
	}
	if evt.ModelUsed != "claude-sonnet-4-20250514" {
		t.Errorf("ModelUsed = %q, want %q", evt.ModelUsed, "claude-sonnet-4-20250514")
	}
}

func TestParseSSEEvent_retrying(t *testing.T) {
	evt := ParseSSEEvent("retrying", `{"attempt":3,"wait_ms":10000,"message":"overloaded, backing off"}`)
	if evt.Type != "retrying" {
		t.Errorf("Type = %q, want %q", evt.Type, "retrying")
	}
	if evt.RetryAttempt != 3 {
		t.Errorf("RetryAttempt = %d, want 3", evt.RetryAttempt)
	}
	if evt.RetryWaitMs != 10000 {
		t.Errorf("RetryWaitMs = %d, want 10000", evt.RetryWaitMs)
	}
	if evt.RetryMessage != "overloaded, backing off" {
		t.Errorf("RetryMessage = %q, want %q", evt.RetryMessage, "overloaded, backing off")
	}
}

func TestIsRecoverableSSEStreamErr(t *testing.T) {
	// This tests the error recovery behavior of ParseSSEStream by verifying
	// that unexpected EOF after stream_done/turn_done is tolerated.
	tests := []struct {
		name       string
		input      string
		wantErr    bool
		wantEvents int
	}{
		{
			name:       "unexpected EOF after stream_done is tolerated",
			input:      "event: stream_done\ndata: {\"input_tokens\":1,\"output_tokens\":1,\"stop_reason\":\"end_turn\"}\n\n",
			wantErr:    false,
			wantEvents: 1,
		},
		{
			name:       "unexpected EOF before completion returns error",
			input:      "event: delta\ndata: {\"text\":\"partial\"}\n\n",
			wantErr:    true,
			wantEvents: 0,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := &unexpectedEOFReader{buf: bytes.NewBufferString(tt.input)}
			var events []SSEEvent
			err := ParseSSEStream(r, func(evt SSEEvent) {
				events = append(events, evt)
			})
			if (err != nil) != tt.wantErr {
				t.Errorf("ParseSSEStream() error = %v, wantErr %v", err, tt.wantErr)
			}
			if !tt.wantErr && len(events) != tt.wantEvents {
				t.Errorf("ParseSSEStream() events = %d, want %d", len(events), tt.wantEvents)
			}
		})
	}
}

func TestParseSSEEvent_unknown_event(t *testing.T) {
	evt := ParseSSEEvent("something_new", `{"foo":"bar"}`)
	if evt.Type != "" {
		t.Errorf("expected empty Type for unknown event, got %+v", evt)
	}
}

func TestParseSSEEvent_invalid_json(t *testing.T) {
	tests := []struct {
		name string
		data string
	}{
		{"not json at all", `not json`},
		{"truncated json", `{"text": "hel`},
		{"empty string", ``},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			evt := ParseSSEEvent("delta", tt.data)
			if evt.Type != "" {
				t.Errorf("expected empty Type for invalid JSON %q, got %+v", tt.data, evt)
			}
		})
	}
}

func TestParseSSEEvent_thinking_delta(t *testing.T) {
	evt := ParseSSEEvent("thinking_delta", `{"text":"step 1"}`)
	if evt.Type != "thinking_delta" {
		t.Errorf("Type = %q, want %q", evt.Type, "thinking_delta")
	}
	if evt.ThinkingDeltaText != "step 1" {
		t.Errorf("ThinkingDeltaText = %q, want %q", evt.ThinkingDeltaText, "step 1")
	}
}

func TestDaemonClient_ParsesThinkingDeltaSSE(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		fmt.Fprintf(w, "event: thinking_delta\ndata: {\"text\":\"step 1\"}\n\n")
		fmt.Fprintf(w, "event: turn_done\ndata: {\"stop_reason\":\"end_turn\"}\n\n")
	}))
	defer ts.Close()

	client := NewDaemonClient(0)
	client.SetBaseURL(ts.URL)

	var events []SSEEvent
	err := client.Submit("test-session", "hello", nil, "", func(evt SSEEvent) {
		events = append(events, evt)
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(events) != 2 {
		t.Fatalf("expected 2 events, got %d", len(events))
	}
	if events[0].Type != "thinking_delta" {
		t.Errorf("expected thinking_delta event, got %q", events[0].Type)
	}
	if events[0].ThinkingDeltaText != "step 1" {
		t.Errorf("ThinkingDeltaText = %q, want %q", events[0].ThinkingDeltaText, "step 1")
	}
	if events[1].Type != "turn_done" {
		t.Errorf("expected turn_done event, got %q", events[1].Type)
	}
}

func TestParseSSEEvent_missing_fields(t *testing.T) {
	// Valid JSON but none of the expected fields present — all should be zero values.
	tests := []struct {
		name      string
		eventType string
	}{
		{"delta with empty object", "delta"},
		{"thinking_delta with empty object", "thinking_delta"},
		{"tool_start with empty object", "tool_start"},
		{"tool_done with empty object", "tool_done"},
		{"stream_done with empty object", "stream_done"},
		{"ask_user with empty object", "ask_user"},
		{"error with empty object", "error"},
		{"titled with empty object", "titled"},
		{"retrying with empty object", "retrying"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			evt := ParseSSEEvent(tt.eventType, `{}`)
			if evt.Type != tt.eventType {
				t.Errorf("Type = %q, want %q", evt.Type, tt.eventType)
			}
			// All fields except Type should be zero values.
			if evt.DeltaText != "" {
				t.Errorf("DeltaText = %q, want empty", evt.DeltaText)
			}
			if evt.ToolUseID != "" {
				t.Errorf("ToolUseID = %q, want empty", evt.ToolUseID)
			}
			if evt.ToolName != "" {
				t.Errorf("ToolName = %q, want empty", evt.ToolName)
			}
			if evt.ToolResult != "" {
				t.Errorf("ToolResult = %q, want empty", evt.ToolResult)
			}
			if evt.ToolIsError != false {
				t.Errorf("ToolIsError = %v, want false", evt.ToolIsError)
			}
			if evt.InputTokens != 0 {
				t.Errorf("InputTokens = %d, want 0", evt.InputTokens)
			}
			if evt.OutputTokens != 0 {
				t.Errorf("OutputTokens = %d, want 0", evt.OutputTokens)
			}
			if evt.CacheCreationInputTokens != 0 {
				t.Errorf("CacheCreationInputTokens = %d, want 0", evt.CacheCreationInputTokens)
			}
			if evt.CacheReadInputTokens != 0 {
				t.Errorf("CacheReadInputTokens = %d, want 0", evt.CacheReadInputTokens)
			}
			if evt.StopReason != "" {
				t.Errorf("StopReason = %q, want empty", evt.StopReason)
			}
			if evt.AskID != "" {
				t.Errorf("AskID = %q, want empty", evt.AskID)
			}
			if evt.AskPrompt != "" {
				t.Errorf("AskPrompt = %q, want empty", evt.AskPrompt)
			}
			if evt.ErrorMsg != "" {
				t.Errorf("ErrorMsg = %q, want empty", evt.ErrorMsg)
			}
			if evt.Title != "" {
				t.Errorf("Title = %q, want empty", evt.Title)
			}
			if evt.Tags != "" {
				t.Errorf("Tags = %q, want empty", evt.Tags)
			}
			if evt.ModelUsed != "" {
				t.Errorf("ModelUsed = %q, want empty", evt.ModelUsed)
			}
			if evt.RetryAttempt != 0 {
				t.Errorf("RetryAttempt = %d, want 0", evt.RetryAttempt)
			}
			if evt.RetryWaitMs != 0 {
				t.Errorf("RetryWaitMs = %d, want 0", evt.RetryWaitMs)
			}
			if evt.RetryMessage != "" {
				t.Errorf("RetryMessage = %q, want empty", evt.RetryMessage)
			}
		})
	}
}
