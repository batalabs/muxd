// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package provider

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/batalabs/muxd/internal/domain"
)

func TestSetOllamaBaseURL_StripsControlChars(t *testing.T) {
	prev := ollamaBaseURL
	t.Cleanup(func() { SetOllamaBaseURL(prev) })

	tests := []struct {
		name  string
		input string
		want  string
	}{
		{"null prefix", "\x00http://localhost:11434", "http://localhost:11434"},
		{"null suffix", "http://localhost:11434\x00", "http://localhost:11434"},
		{"embedded null", "http://\x00localhost:11434", "http://localhost:11434"},
		{"normal URL unchanged", "http://localhost:11434", "http://localhost:11434"},
		{"empty resets to default", "", "http://localhost:11434"},
		{"trailing slash stripped", "http://localhost:11434/", "http://localhost:11434"},
		{"private IP accepted", "http://192.168.1.10:11434", "http://192.168.1.10:11434"},
		{"10.x accepted", "http://10.0.0.5:11434", "http://10.0.0.5:11434"},
		{"public IP rejected", "http://8.8.8.8:11434", "http://localhost:11434"},
		{"public hostname rejected", "http://evil.example.com:11434", "http://localhost:11434"},
		{"path stripped", "http://localhost:11434/some/path", "http://localhost:11434"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			SetOllamaBaseURL(tt.input)
			if ollamaBaseURL != tt.want {
				t.Errorf("ollamaBaseURL = %q, want %q", ollamaBaseURL, tt.want)
			}
		})
	}
}

func TestIsPrivateHost(t *testing.T) {
	cases := []struct {
		host string
		want bool
	}{
		{"localhost", true},
		{"mybox", true},
		{"127.0.0.1", true},
		{"::1", true},
		{"10.0.0.1", true},
		{"172.16.0.1", true},
		{"172.31.255.255", true},
		{"192.168.1.1", true},
		{"fc00::1", true},
		{"8.8.8.8", false},
		{"1.1.1.1", false},
		{"172.32.0.1", false}, // just outside 172.16/12
		{"evil.example.com", false},
	}
	for _, tc := range cases {
		t.Run(tc.host, func(t *testing.T) {
			got := isPrivateHost(tc.host)
			if got != tc.want {
				t.Errorf("isPrivateHost(%q) = %v, want %v", tc.host, got, tc.want)
			}
		})
	}
}

func TestOllamaProvider_StreamMessage_TextOnly(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/chat" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/x-ndjson")
		fmt.Fprintln(w, `{"message":{"content":"Hello "},"done":false}`)
		fmt.Fprintln(w, `{"message":{"content":"world"},"prompt_eval_count":12,"eval_count":7,"done":true,"done_reason":"stop"}`)
	}))
	defer ts.Close()

	prev := ollamaBaseURL
	SetOllamaBaseURL(ts.URL)
	t.Cleanup(func() { SetOllamaBaseURL(prev) })

	p := &OllamaProvider{}
	var deltas []string
	blocks, stop, usage, err := p.StreamMessage(context.Background(), "", "gemma3:4b", nil, nil, "", StreamCallbacks{OnText: func(s string) {
		deltas = append(deltas, s)
	}})
	if err != nil {
		t.Fatalf("StreamMessage error: %v", err)
	}
	if stop != "end_turn" {
		t.Fatalf("stop = %q, want end_turn", stop)
	}
	if usage.InputTokens != 12 || usage.OutputTokens != 7 {
		t.Fatalf("usage = %+v, want input=12 output=7", usage)
	}
	if got := strings.Join(deltas, ""); got != "Hello world" {
		t.Fatalf("delta concat = %q", got)
	}
	if len(blocks) != 1 || blocks[0].Type != "text" || blocks[0].Text != "Hello world" {
		t.Fatalf("unexpected blocks: %+v", blocks)
	}
}

func TestOllamaProvider_StreamMessage_ToolUse(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-ndjson")
		fmt.Fprintln(w, `{"message":{"tool_calls":[{"function":{"name":"list_files","arguments":{"path":"."}}}]}, "done":true}`)
	}))
	defer ts.Close()

	prev := ollamaBaseURL
	SetOllamaBaseURL(ts.URL)
	t.Cleanup(func() { SetOllamaBaseURL(prev) })

	p := &OllamaProvider{}
	toolSpecs := []ToolSpec{
		{
			Name:        "list_files",
			Description: "List files",
			Properties: map[string]ToolProp{
				"path": {Type: "string"},
			},
			Required: []string{"path"},
		},
	}
	blocks, stop, _, err := p.StreamMessage(context.Background(), "", "gemma3:4b", nil, toolSpecs, "", StreamCallbacks{})
	if err != nil {
		t.Fatalf("StreamMessage error: %v", err)
	}
	if stop != "tool_use" {
		t.Fatalf("stop = %q, want tool_use", stop)
	}
	if len(blocks) != 1 || blocks[0].Type != "tool_use" {
		t.Fatalf("unexpected blocks: %+v", blocks)
	}
	if blocks[0].ToolName != "list_files" {
		t.Fatalf("tool name = %q, want list_files", blocks[0].ToolName)
	}
	if blocks[0].ToolInput["path"] != "." {
		t.Fatalf("tool input path = %#v, want \".\"", blocks[0].ToolInput["path"])
	}
}

func TestBuildOllamaMessages_MapsToolHistory(t *testing.T) {
	history := []domain.TranscriptMessage{
		{
			Role: "assistant",
			Blocks: []domain.ContentBlock{
				{Type: "text", Text: "I'll list files."},
				{Type: "tool_use", ToolUseID: "t1", ToolName: "list_files", ToolInput: map[string]any{"path": "."}},
			},
		},
		{
			Role: "user",
			Blocks: []domain.ContentBlock{
				{Type: "tool_result", ToolUseID: "t1", ToolName: "list_files", ToolResult: "a.txt\nb.txt"},
			},
		},
	}
	msgs := buildOllamaMessages(history, "")
	if len(msgs) < 2 {
		t.Fatalf("expected at least 2 messages, got %d", len(msgs))
	}
	if msgs[0]["role"] != "assistant" {
		t.Fatalf("first role = %#v, want assistant", msgs[0]["role"])
	}
	if msgs[1]["role"] != "tool" {
		t.Fatalf("second role = %#v, want tool", msgs[1]["role"])
	}
}

func TestOllamaProvider_StreamMessage_FallsBackWhenModelLacksToolSupport(t *testing.T) {
	callCount := 0
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callCount++
		if callCount == 1 {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"error":"registry.ollama.ai/library/gemma3:4b does not support tools"}`)
			return
		}
		w.Header().Set("Content-Type", "application/x-ndjson")
		fmt.Fprintln(w, `{"message":{"content":"Tool-free fallback works"},"done":true,"done_reason":"stop"}`)
	}))
	defer ts.Close()

	prev := ollamaBaseURL
	SetOllamaBaseURL(ts.URL)
	t.Cleanup(func() { SetOllamaBaseURL(prev) })

	p := &OllamaProvider{}
	toolSpecs := []ToolSpec{
		{
			Name:        "list_files",
			Description: "List files",
			Properties: map[string]ToolProp{
				"path": {Type: "string"},
			},
			Required: []string{"path"},
		},
	}
	blocks, stop, _, err := p.StreamMessage(context.Background(), "", "gemma3:4b", nil, toolSpecs, "", StreamCallbacks{})
	if err != nil {
		t.Fatalf("StreamMessage error: %v", err)
	}
	if callCount != 2 {
		t.Fatalf("expected 2 requests (tools + fallback), got %d", callCount)
	}
	if stop != "end_turn" {
		t.Fatalf("stop = %q, want end_turn", stop)
	}
	if len(blocks) != 1 || blocks[0].Type != "text" {
		t.Fatalf("unexpected blocks: %+v", blocks)
	}
	if blocks[0].Text != "Tool-free fallback works" {
		t.Fatalf("text = %q", blocks[0].Text)
	}
}

func TestBuildOllamaMessages_ImageBlock(t *testing.T) {
	msgs := []domain.TranscriptMessage{
		{
			Role: "user",
			Blocks: []domain.ContentBlock{
				{Type: "image", MediaType: "image/png", Base64Data: "aWNvbg=="},
				{Type: "text", Text: "describe this"},
			},
		},
	}
	result := buildOllamaMessages(msgs, "")
	if len(result) != 1 {
		t.Fatalf("expected 1 message, got %d", len(result))
	}
	if result[0]["role"] != "user" {
		t.Errorf("expected user role, got %v", result[0]["role"])
	}
	images, ok := result[0]["images"].([]string)
	if !ok {
		t.Fatal("expected images array")
	}
	if len(images) != 1 || images[0] != "aWNvbg==" {
		t.Errorf("unexpected images: %v", images)
	}
	if result[0]["content"] != "describe this" {
		t.Errorf("expected 'describe this', got %v", result[0]["content"])
	}
}

func TestOllamaProvider_StreamMessage_toolCallsInSeparateChunks(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-ndjson")
		fmt.Fprintln(w, `{"message":{"tool_calls":[{"function":{"name":"file_read","arguments":{"path":"a.go"}}}]},"done":false}`)
		fmt.Fprintln(w, `{"message":{"tool_calls":[{"function":{"name":"file_read","arguments":{"path":"b.go"}}}]},"done":false}`)
		fmt.Fprintln(w, `{"message":{"content":""},"done":true,"done_reason":"stop"}`)
	}))
	defer ts.Close()

	prev := ollamaBaseURL
	SetOllamaBaseURL(ts.URL)
	t.Cleanup(func() { SetOllamaBaseURL(prev) })

	p := &OllamaProvider{}
	blocks, stop, _, err := p.StreamMessage(context.Background(), "", "qwen3", nil, nil, "", StreamCallbacks{})
	if err != nil {
		t.Fatalf("StreamMessage error: %v", err)
	}
	if stop != "tool_use" {
		t.Fatalf("stop = %q, want tool_use", stop)
	}
	if len(blocks) != 2 {
		t.Fatalf("got %d blocks, want 2 tool calls: %+v", len(blocks), blocks)
	}
	ids := map[string]bool{}
	for i, want := range []string{"a.go", "b.go"} {
		if blocks[i].ToolInput["path"] != want {
			t.Errorf("block %d path = %v, want %s", i, blocks[i].ToolInput["path"], want)
		}
		ids[blocks[i].ToolUseID] = true
	}
	if len(ids) != 2 {
		t.Errorf("tool_use ids are not unique: %+v", blocks)
	}
}
