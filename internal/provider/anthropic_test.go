// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/batalabs/muxd/internal/domain"
)

func TestBuildAnthropicMessages_ImageBlock(t *testing.T) {
	msgs := []domain.TranscriptMessage{
		{
			Role: "user",
			Blocks: []domain.ContentBlock{
				{Type: "image", MediaType: "image/png", Base64Data: "aWNvbg==", ImagePath: "test.png"},
				{Type: "text", Text: "describe this"},
			},
		},
	}
	result := buildAnthropicMessages(msgs)
	if len(result) != 1 {
		t.Fatalf("expected 1 message, got %d", len(result))
	}

	var blocks []anthropicContentBlock
	if err := json.Unmarshal(result[0].Content, &blocks); err != nil {
		t.Fatalf("unmarshal content: %v", err)
	}
	if len(blocks) != 2 {
		t.Fatalf("expected 2 blocks, got %d", len(blocks))
	}
	if blocks[0].Type != "image" {
		t.Errorf("expected image block, got %s", blocks[0].Type)
	}
	if blocks[0].Source == nil {
		t.Fatal("expected image source")
	}
	if blocks[0].Source.Type != "base64" {
		t.Errorf("expected base64 source type, got %s", blocks[0].Source.Type)
	}
	if blocks[0].Source.MediaType != "image/png" {
		t.Errorf("expected image/png media type, got %s", blocks[0].Source.MediaType)
	}
	if blocks[0].Source.Data != "aWNvbg==" {
		t.Errorf("expected base64 data, got %s", blocks[0].Source.Data)
	}
	if blocks[1].Type != "text" {
		t.Errorf("expected text block, got %s", blocks[1].Type)
	}
	if blocks[1].Text != "describe this" {
		t.Errorf("expected 'describe this', got %s", blocks[1].Text)
	}
}

func TestBuildAnthropicMessages_NoImages(t *testing.T) {
	msgs := []domain.TranscriptMessage{
		{Role: "user", Content: "hello world"},
	}
	result := buildAnthropicMessages(msgs)
	if len(result) != 1 {
		t.Fatalf("expected 1 message, got %d", len(result))
	}
	// Should be a plain text message, not blocks
	var text string
	if err := json.Unmarshal(result[0].Content, &text); err != nil {
		t.Fatalf("expected plain text content: %v", err)
	}
	if text != "hello world" {
		t.Errorf("expected 'hello world', got %q", text)
	}
}

func TestAnthropic_RequestIncludesThinking(t *testing.T) {
	var captured []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		captured, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		// Minimal valid stream
		fmt.Fprintf(w, "data: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":1,\"output_tokens\":1}}}\n\n")
		fmt.Fprintf(w, "data: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"}}\n\n")
	}))
	defer srv.Close()

	TestAPIURL = srv.URL
	defer func() { TestAPIURL = "" }()

	p := &AnthropicProvider{}
	_, _, _, err := p.StreamMessageWithBudget(context.Background(), "k", "claude-sonnet-4-6",
		[]domain.TranscriptMessage{{Role: "user", Content: "hi"}},
		nil, "sys", StreamCallbacks{}, 4096)
	if err != nil {
		t.Fatalf("stream: %v", err)
	}
	if !strings.Contains(string(captured), `"thinking":{"type":"enabled","budget_tokens":4096}`) {
		t.Fatalf("request did not include thinking field: %s", captured)
	}
}

func TestAnthropic_BetaHeader_InterleavedThinking(t *testing.T) {
	var capturedBeta string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedBeta = r.Header.Get("anthropic-beta")
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":1,\"output_tokens\":1}}}\n\n")
		fmt.Fprintf(w, "data: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"}}\n\n")
	}))
	defer srv.Close()
	TestAPIURL = srv.URL
	defer func() { TestAPIURL = "" }()

	p := &AnthropicProvider{}
	_, _, _, err := p.StreamMessageWithBudget(context.Background(), "k", "claude-sonnet-4-6",
		[]domain.TranscriptMessage{{Role: "user", Content: "hi"}}, nil, "sys", StreamCallbacks{}, 4096)
	if err != nil {
		t.Fatalf("stream: %v", err)
	}
	if !strings.Contains(capturedBeta, "interleaved-thinking-2025-05-14") {
		t.Fatalf("beta header missing interleaved-thinking: %q", capturedBeta)
	}
}

func TestAnthropic_BetaHeader_NoInterleavedWhenBudgetZero(t *testing.T) {
	var capturedBeta string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedBeta = r.Header.Get("anthropic-beta")
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":1,\"output_tokens\":1}}}\n\n")
		fmt.Fprintf(w, "data: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"}}\n\n")
	}))
	defer srv.Close()
	TestAPIURL = srv.URL
	defer func() { TestAPIURL = "" }()

	p := &AnthropicProvider{}
	_, _, _, err := p.StreamMessageWithBudget(context.Background(), "k", "claude-sonnet-4-6",
		[]domain.TranscriptMessage{{Role: "user", Content: "hi"}}, nil, "sys", StreamCallbacks{}, 0)
	if err != nil {
		t.Fatalf("stream: %v", err)
	}
	if strings.Contains(capturedBeta, "interleaved-thinking") {
		t.Fatalf("beta header should not include interleaved-thinking when budget=0: %q", capturedBeta)
	}
}

func TestAnthropic_StreamsThinkingDeltas(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":1,\"output_tokens\":1}}}\n\n")
		fmt.Fprintf(w, "data: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"thinking\"}}\n\n")
		fmt.Fprintf(w, "data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"thinking_delta\",\"thinking\":\"Step one: \"}}\n\n")
		fmt.Fprintf(w, "data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"thinking_delta\",\"thinking\":\"check the file\"}}\n\n")
		fmt.Fprintf(w, "data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"signature_delta\",\"signature\":\"sig123\"}}\n\n")
		fmt.Fprintf(w, "data: {\"type\":\"content_block_stop\",\"index\":0}\n\n")
		fmt.Fprintf(w, "data: {\"type\":\"content_block_start\",\"index\":1,\"content_block\":{\"type\":\"text\"}}\n\n")
		fmt.Fprintf(w, "data: {\"type\":\"content_block_delta\",\"index\":1,\"delta\":{\"type\":\"text_delta\",\"text\":\"answer\"}}\n\n")
		fmt.Fprintf(w, "data: {\"type\":\"content_block_stop\",\"index\":1}\n\n")
		fmt.Fprintf(w, "data: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"}}\n\n")
	}))
	defer srv.Close()
	TestAPIURL = srv.URL
	defer func() { TestAPIURL = "" }()

	var thinkChunks []string
	cb := StreamCallbacks{
		OnThinking: func(s string) { thinkChunks = append(thinkChunks, s) },
	}

	p := &AnthropicProvider{}
	blocks, _, _, err := p.StreamMessageWithBudget(context.Background(), "k", "claude-sonnet-4-6",
		[]domain.TranscriptMessage{{Role: "user", Content: "hi"}}, nil, "sys", cb, 4096)
	if err != nil {
		t.Fatalf("stream: %v", err)
	}
	if len(thinkChunks) != 2 || thinkChunks[0] != "Step one: " || thinkChunks[1] != "check the file" {
		t.Fatalf("thinking chunks wrong: %v", thinkChunks)
	}

	var thinking *domain.ContentBlock
	for i := range blocks {
		if blocks[i].Type == "thinking" {
			thinking = &blocks[i]
			break
		}
	}
	if thinking == nil {
		t.Fatalf("no thinking block in result: %+v", blocks)
	}
	if thinking.Text != "Step one: check the file" {
		t.Fatalf("thinking text wrong: %q", thinking.Text)
	}
	if thinking.Signature != "sig123" {
		t.Fatalf("thinking signature wrong: %q", thinking.Signature)
	}
}

func TestAnthropic_RoundTripsThinkingBlocks(t *testing.T) {
	var captured []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		captured, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":1,\"output_tokens\":1}}}\n\n")
		fmt.Fprintf(w, "data: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"}}\n\n")
	}))
	defer srv.Close()
	TestAPIURL = srv.URL
	defer func() { TestAPIURL = "" }()

	history := []domain.TranscriptMessage{
		{Role: "user", Content: "hi"},
		{Role: "assistant", Blocks: []domain.ContentBlock{
			{Type: "thinking", Text: "thought", Signature: "abc"},
			{Type: "text", Text: "hello"},
		}},
		{Role: "user", Content: "again"},
	}

	p := &AnthropicProvider{}
	_, _, _, err := p.StreamMessageWithBudget(context.Background(), "k", "claude-sonnet-4-6",
		history, nil, "sys", StreamCallbacks{}, 4096)
	if err != nil {
		t.Fatalf("stream: %v", err)
	}
	got := string(captured)
	if !strings.Contains(got, `"type":"thinking"`) {
		t.Fatalf("request body missing thinking block: %s", got)
	}
	if !strings.Contains(got, `"signature":"abc"`) {
		t.Fatalf("request body missing signature: %s", got)
	}
	if !strings.Contains(got, `"thinking":"thought"`) {
		t.Fatalf("request body missing thinking text: %s", got)
	}
}
