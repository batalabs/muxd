// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/batalabs/muxd/internal/domain"
)

func TestGrokProvider_Name(t *testing.T) {
	p := &GrokProvider{}
	if p.Name() != "grok" {
		t.Errorf("Name() = %q", p.Name())
	}
}

func TestMistralProvider_Name(t *testing.T) {
	p := &MistralProvider{}
	if p.Name() != "mistral" {
		t.Errorf("Name() = %q", p.Name())
	}
}

func TestOpenAIProvider_Name(t *testing.T) {
	p := &OpenAIProvider{}
	if p.Name() != "openai" {
		t.Errorf("Name() = %q", p.Name())
	}
}

func TestGrokProvider_FetchModels(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-key" {
			w.WriteHeader(401)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]string{
				{"id": "grok-1", "display_name": "Grok 1"},
			},
		})
	}))
	defer ts.Close()

	// Grok uses a const for base URL -we test via the common httptest pattern
	// by testing FetchModels error path instead
	p := &GrokProvider{}
	_, err := p.FetchModels("")
	if err == nil {
		t.Error("expected error with empty API key on real endpoint")
	}
}

func TestMistralProvider_FetchModels_error(t *testing.T) {
	p := &MistralProvider{}
	_, err := p.FetchModels("")
	if err == nil {
		t.Error("expected error with empty API key on real endpoint")
	}
}

func TestGrokProvider_StreamMessage_error(t *testing.T) {
	p := &GrokProvider{}
	_, _, _, err := p.StreamMessage(context.Background(), "", "grok-1", nil, nil, "", StreamCallbacks{})
	if err == nil {
		t.Error("expected error with empty API key")
	}
}

func TestMistralProvider_StreamMessage_error(t *testing.T) {
	p := &MistralProvider{}
	_, _, _, err := p.StreamMessage(context.Background(), "", "mistral-large", nil, nil, "", StreamCallbacks{})
	if err == nil {
		t.Error("expected error with empty API key")
	}
}

func TestFireworksProvider_StreamMessage_httpError(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(429)
		w.Header().Set("retry-after-ms", "5000")
		fmt.Fprint(w, `{"error":{"type":"rate_limit_error","message":"slow down"}}`)
	}))
	defer ts.Close()

	orig := fireworksAPIBaseURL
	setFireworksBaseURL(ts.URL)
	defer setFireworksBaseURL(orig)

	p := &FireworksProvider{}
	_, _, _, err := p.StreamMessage(context.Background(), "key", "model", nil, nil, "", StreamCallbacks{})
	if err == nil {
		t.Fatal("expected error")
	}
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("expected *APIError in the chain, got %T", err)
	}
	if apiErr.StatusCode != 429 {
		t.Errorf("status = %d", apiErr.StatusCode)
	}
}

func TestZAIProvider_StreamMessage_httpError(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
		fmt.Fprint(w, `{"error":{"type":"server_error","message":"internal"}}`)
	}))
	defer ts.Close()

	orig := zaiAPIBaseURL
	setZAIBaseURL(ts.URL)
	defer setZAIBaseURL(orig)

	p := &ZAIProvider{}
	_, _, _, err := p.StreamMessage(context.Background(), "key", "model", nil, nil, "", StreamCallbacks{})
	if err == nil {
		t.Fatal("expected error")
	}
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("expected *APIError in the chain, got %T", err)
	}
	if apiErr.StatusCode != 500 {
		t.Errorf("status = %d", apiErr.StatusCode)
	}
}

func TestFireworksProvider_StreamMessage_success(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"hi\"}}]}\n\n")
		fmt.Fprint(w, "data: {\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":5,\"completion_tokens\":1}}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer ts.Close()

	orig := fireworksAPIBaseURL
	setFireworksBaseURL(ts.URL)
	defer setFireworksBaseURL(orig)

	p := &FireworksProvider{}
	blocks, stop, usage, err := p.StreamMessage(context.Background(), "key", "model", nil, nil, "sys", StreamCallbacks{OnText: func(s string) {}})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if stop != "end_turn" {
		t.Errorf("stop = %q", stop)
	}
	if len(blocks) != 1 || blocks[0].Text != "hi" {
		t.Errorf("blocks = %+v", blocks)
	}
	if usage.InputTokens != 5 {
		t.Errorf("usage = %+v", usage)
	}
}

func TestZAIProvider_StreamMessage_success(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"hello\"}}]}\n\n")
		fmt.Fprint(w, "data: {\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer ts.Close()

	orig := zaiAPIBaseURL
	setZAIBaseURL(ts.URL)
	defer setZAIBaseURL(orig)

	p := &ZAIProvider{}
	blocks, _, _, err := p.StreamMessage(context.Background(), "key", "model", nil, nil, "", StreamCallbacks{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(blocks) != 1 || blocks[0].Text != "hello" {
		t.Errorf("blocks = %+v", blocks)
	}
}

func TestOpenAI_StreamsReasoningDeltas(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"Step 1\"}}]}\n\n")
		fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"reasoning_content\":\" then 2\"}}]}\n\n")
		fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":\"answer\"}}]}\n\n")
		fmt.Fprintf(w, "data: {\"choices\":[{\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":1,\"completion_tokens\":1}}\n\n")
		fmt.Fprintf(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	p := &OpenAIProvider{BaseURL: srv.URL}
	var thinkChunks []string
	cb := StreamCallbacks{
		OnText:     func(s string) {},
		OnThinking: func(s string) { thinkChunks = append(thinkChunks, s) },
	}
	blocks, _, _, err := p.StreamMessage(context.Background(), "k", "deepseek-reasoner", nil, nil, "sys", cb)
	if err != nil {
		t.Fatalf("stream: %v", err)
	}
	if len(thinkChunks) != 2 || thinkChunks[0] != "Step 1" || thinkChunks[1] != " then 2" {
		t.Fatalf("thinking chunks wrong: %v", thinkChunks)
	}
	var thinking *domain.ContentBlock
	for i := range blocks {
		if blocks[i].Type == "thinking" {
			thinking = &blocks[i]
			break
		}
	}
	if thinking == nil || thinking.Text != "Step 1 then 2" {
		t.Fatalf("thinking block wrong: %+v", blocks)
	}
}

func TestOpenAI_ReasoningEffortAutoForO3(t *testing.T) {
	var captured []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		captured, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: {\"choices\":[{\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":1,\"completion_tokens\":1}}\n\n")
		fmt.Fprintf(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()
	p := &OpenAIProvider{BaseURL: srv.URL}
	_, _, _, err := p.StreamMessage(context.Background(), "k", "o3-mini", nil, nil, "sys", StreamCallbacks{})
	if err != nil {
		t.Fatalf("stream: %v", err)
	}
	if !strings.Contains(string(captured), `"reasoning_effort":"high"`) {
		t.Fatalf("o3 request should include reasoning_effort=high: %s", captured)
	}
}

func TestOpenAI_ReasoningEffortRespectsOverride(t *testing.T) {
	var captured []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		captured, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: {\"choices\":[{\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":1,\"completion_tokens\":1}}\n\n")
		fmt.Fprintf(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()
	p := &OpenAIProvider{BaseURL: srv.URL}
	p.SetReasoningEffort("low")
	_, _, _, err := p.StreamMessage(context.Background(), "k", "o3-mini", nil, nil, "sys", StreamCallbacks{})
	if err != nil {
		t.Fatalf("stream: %v", err)
	}
	if !strings.Contains(string(captured), `"reasoning_effort":"low"`) {
		t.Fatalf("expected reasoning_effort=low after override: %s", captured)
	}
}

func TestOpenAI_ReasoningEffortAbsentForGPT4(t *testing.T) {
	var captured []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		captured, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: {\"choices\":[{\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":1,\"completion_tokens\":1}}\n\n")
		fmt.Fprintf(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()
	p := &OpenAIProvider{BaseURL: srv.URL}
	_, _, _, err := p.StreamMessage(context.Background(), "k", "gpt-4o", nil, nil, "sys", StreamCallbacks{})
	if err != nil {
		t.Fatalf("stream: %v", err)
	}
	if strings.Contains(string(captured), `"reasoning_effort"`) {
		t.Fatalf("gpt-4o request should not include reasoning_effort: %s", captured)
	}
}
