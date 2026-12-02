// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/batalabs/muxd/internal/domain"
)

func TestNewHTTPError_Classification(t *testing.T) {
	tests := []struct {
		name        string
		provider    string
		status      int
		body        string
		wantKind    ErrorKind
		wantMessage string // substring of Message
		wantRaw     string // substring of Raw
	}{
		{"zai no balance", "zai", 429, `{"error":{"code":"1113","message":"Insufficient balance or no resource package. Please recharge."}}`, KindQuota, "Z.ai account has no balance", "Insufficient balance"},
		{"zai numeric code", "zai", 429, `{"error":{"code":1113,"message":"Insufficient balance"}}`, KindQuota, "no balance", "Insufficient balance"},
		{"zai bad key", "zai", 401, `{"error":{"code":"1002","message":"Authorization Token非法"}}`, KindAuth, "/config set zai.api_key", "Authorization"},
		{"zai rate limit", "zai", 429, `{"error":{"code":"1302","message":"High concurrency"}}`, KindRateLimited, "rate limiting", "High concurrency"},
		{"anthropic bad key", "anthropic", 401, `{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`, KindAuth, "/config set anthropic.api_key", "invalid x-api-key"},
		{"anthropic no credit", "anthropic", 400, `{"type":"error","error":{"type":"invalid_request_error","message":"Your credit balance is too low to access the Anthropic API."}}`, KindQuota, "no credit", "credit balance"},
		{"anthropic overloaded", "anthropic", 529, `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`, KindUnavailable, "overloaded or unavailable", "Overloaded"},
		{"anthropic rate limit", "anthropic", 429, `{"type":"error","error":{"type":"rate_limit_error","message":"slow down"}}`, KindRateLimited, "rate limiting", "slow down"},
		{"anthropic unknown model", "anthropic", 404, `{"type":"error","error":{"type":"not_found_error","message":"model: claude-nope"}}`, KindModelNotFound, `does not offer model "llama3"`, "model: claude-nope"},
		{"openai quota", "openai", 429, `{"error":{"message":"You exceeded your current quota","type":"insufficient_quota","code":"insufficient_quota"}}`, KindQuota, "no credit", "exceeded your current quota"},
		{"openai rate limit", "openai", 429, `{"error":{"message":"Rate limit reached","type":"requests","code":"rate_limit_exceeded"}}`, KindRateLimited, "rate limiting", "Rate limit reached"},
		{"openai bad key", "openai", 401, `{"error":{"message":"Incorrect API key provided","type":"invalid_request_error","code":"invalid_api_key"}}`, KindAuth, "rejected the API key", "Incorrect API key"},
		{"openai unknown model", "openai", 404, `{"error":{"message":"The model does not exist","type":"invalid_request_error","code":"model_not_found"}}`, KindModelNotFound, "/model", "does not exist"},
		{"payment required", "deepinfra", 402, `{"error":{"message":"payment required"}}`, KindQuota, "no credit", "payment required"},
		{"bad request", "mistral", 400, `{"error":{"message":"messages too long","type":"invalid_request_error"}}`, KindBadRequest, "rejected the request", "messages too long"},
		{"server error with plain body", "grok", 502, `Bad Gateway`, KindUnavailable, "unavailable", "Bad Gateway"},
		{"ollama model not pulled", "ollama", 404, `{"error":"model \"llama3\" not found, try pulling it first"}`, KindModelNotFound, "ollama pull llama3", "not found"},
		{"unknown status", "openai", 418, `{"error":{"message":"teapot"}}`, KindUnknown, "returned an error", "teapot"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			pe := newHTTPError(tc.provider, "llama3", tc.status, nil, []byte(tc.body))
			if pe.Kind != tc.wantKind {
				t.Errorf("Kind = %q, want %q", pe.Kind, tc.wantKind)
			}
			if !strings.Contains(pe.Message, tc.wantMessage) {
				t.Errorf("Message = %q, want it to contain %q", pe.Message, tc.wantMessage)
			}
			if !strings.Contains(pe.Raw, tc.wantRaw) {
				t.Errorf("Raw = %q, want it to contain %q", pe.Raw, tc.wantRaw)
			}
			if pe.Provider != tc.provider || pe.Status != tc.status {
				t.Errorf("Provider/Status = %q/%d, want %q/%d", pe.Provider, pe.Status, tc.provider, tc.status)
			}
			if !strings.Contains(pe.Error(), pe.Message) || !strings.Contains(pe.Error(), pe.Raw) {
				t.Errorf("Error() = %q, want it to carry Message and Raw", pe.Error())
			}
		})
	}
}

func TestProviderError_ErrorsAPI(t *testing.T) {
	pe := newHTTPError("zai", "glm-5", 429, http.Header{"Retry-After": {"3"}}, []byte(`{"error":{"code":"1113","message":"Insufficient balance"}}`))
	var err error = fmt.Errorf("turn failed: %w", pe)

	got, ok := AsProviderError(err)
	if !ok || got != pe {
		t.Fatalf("AsProviderError = %v, %v", got, ok)
	}
	var target *ProviderError
	if !errors.As(err, &target) || target.Kind != KindQuota {
		t.Fatalf("errors.As(*ProviderError) failed: %v", target)
	}
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != 429 || apiErr.RetryAfterMs != 3000 {
		t.Fatalf("errors.As(*APIError) = %+v, want the wrapped 429 with retry metadata", apiErr)
	}
	if !errors.Is(err, &ProviderError{Kind: KindQuota}) {
		t.Error("errors.Is should match a ProviderError of the same kind")
	}
	if errors.Is(err, &ProviderError{Kind: KindAuth}) {
		t.Error("errors.Is should not match a ProviderError of another kind")
	}
	if pe.Retryable() {
		t.Error("a quota error must not be retryable")
	}
	if !(&ProviderError{Kind: KindRateLimited}).Retryable() {
		t.Error("a rate limit error must be retryable")
	}
}

func TestProviderError_JSONRoundTrip(t *testing.T) {
	pe := newHTTPError("zai", "glm-5", 429, nil, []byte(`{"error":{"code":"1113","message":"Insufficient balance"}}`))
	raw, err := json.Marshal(pe)
	if err != nil {
		t.Fatal(err)
	}
	var back ProviderError
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	if back.Kind != pe.Kind || back.Provider != pe.Provider || back.Status != pe.Status || back.Message != pe.Message || back.Raw != pe.Raw {
		t.Fatalf("round trip = %+v, want %+v", back, *pe)
	}
	if back.Error() != pe.Error() {
		t.Errorf("Error() after round trip = %q, want %q", back.Error(), pe.Error())
	}
}

func TestStreamMessage_ReturnsProviderError(t *testing.T) {
	zaiBody := `{"error":{"code":"1113","message":"Insufficient balance or no resource package. Please recharge."}}`
	anthropicBody := `{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`
	serve := func(status int, body string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(status)
			fmt.Fprint(w, body)
		}))
	}

	t.Run("zai", func(t *testing.T) {
		ts := serve(429, zaiBody)
		defer ts.Close()
		prev := zaiAPIBaseURL
		setZAIBaseURL(ts.URL)
		t.Cleanup(func() { setZAIBaseURL(prev) })
		_, _, _, err := (&ZAIProvider{}).StreamMessage(context.Background(), "k", "glm-5", nil, nil, "", StreamCallbacks{})
		assertKind(t, err, "zai", KindQuota)
	})
	t.Run("openai", func(t *testing.T) {
		ts := serve(401, `{"error":{"message":"Incorrect API key provided","code":"invalid_api_key"}}`)
		defer ts.Close()
		_, _, _, err := (&OpenAIProvider{BaseURL: ts.URL}).StreamMessage(context.Background(), "k", "gpt-5", nil, nil, "", StreamCallbacks{})
		assertKind(t, err, "openai", KindAuth)
	})
	t.Run("anthropic", func(t *testing.T) {
		ts := serve(401, anthropicBody)
		defer ts.Close()
		_, _, _, err := StreamMessagePureWithURL(context.Background(), ts.URL, "k", "claude-sonnet-4-5", nil, nil, "", StreamCallbacks{})
		assertKind(t, err, "anthropic", KindAuth)
	})
	t.Run("anthropic mid-stream error", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: {\"type\":\"error\",\"error\":{\"type\":\"overloaded_error\",\"message\":\"Overloaded\"}}\n\n")
		}))
		defer ts.Close()
		_, _, _, err := StreamMessagePureWithURL(context.Background(), ts.URL, "k", "claude-sonnet-4-5", nil, nil, "", StreamCallbacks{})
		assertKind(t, err, "anthropic", KindUnavailable)
		var apiErr *APIError
		if !errors.As(err, &apiErr) || !apiErr.IsRetryable() {
			t.Errorf("mid-stream overload should stay a retryable APIError, got %v", err)
		}
	})
	t.Run("ollama model not pulled", func(t *testing.T) {
		ts := serve(404, `{"error":"model \"llama3\" not found, try pulling it first"}`)
		defer ts.Close()
		prev := ollamaBaseURL
		SetOllamaBaseURL(ts.URL)
		t.Cleanup(func() { SetOllamaBaseURL(prev) })
		_, _, _, err := (&OllamaProvider{}).StreamMessage(context.Background(), "", "llama3", nil, nil, "", StreamCallbacks{})
		pe := assertKind(t, err, "ollama", KindModelNotFound)
		if pe != nil && !strings.Contains(pe.Message, "ollama pull llama3") {
			t.Errorf("Message = %q, want the pull command", pe.Message)
		}
	})
	t.Run("ollama not running", func(t *testing.T) {
		ts := serve(200, "")
		url := ts.URL
		ts.Close() // nothing listens on url now
		prev := ollamaBaseURL
		SetOllamaBaseURL(url)
		t.Cleanup(func() { SetOllamaBaseURL(prev) })
		_, _, _, err := (&OllamaProvider{}).StreamMessage(context.Background(), "", "llama3", nil, nil, "", StreamCallbacks{})
		pe := assertKind(t, err, "ollama", KindNetwork)
		if pe != nil && !strings.Contains(pe.Message, "ollama serve") {
			t.Errorf("Message = %q, want the start command", pe.Message)
		}
	})
	t.Run("canceled request is not a provider error", func(t *testing.T) {
		ts := serve(200, "")
		defer ts.Close()
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, _, _, err := (&OpenAIProvider{BaseURL: ts.URL}).StreamMessage(ctx, "k", "gpt-5", nil, nil, "", StreamCallbacks{})
		if _, ok := AsProviderError(err); ok || !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want a plain context.Canceled", err)
		}
	})
}

func TestStreamMessage_ImageErrorKeepsHint(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(400)
		fmt.Fprint(w, `{"error":{"message":"Invalid content type image_url"}}`)
	}))
	defer ts.Close()
	history := []domain.TranscriptMessage{{Role: "user", Blocks: []domain.ContentBlock{
		{Type: "image", MediaType: "image/png", Base64Data: "AAAA"}, {Type: "text", Text: "what is this"},
	}}}
	_, _, _, err := (&OpenAIProvider{BaseURL: ts.URL}).StreamMessage(context.Background(), "k", "gpt-3.5", history, nil, "", StreamCallbacks{})
	pe := assertKind(t, err, "openai", KindBadRequest)
	// The agent strips image blocks when the error says so.
	if pe != nil && !strings.Contains(err.Error(), "may not support images") {
		t.Errorf("Error() = %q, want the image hint", err.Error())
	}
}

func assertKind(t *testing.T, err error, provider string, kind ErrorKind) *ProviderError {
	t.Helper()
	pe, ok := AsProviderError(err)
	if !ok {
		t.Fatalf("err = %v (%T), want a *ProviderError", err, err)
		return nil
	}
	if pe.Provider != provider || pe.Kind != kind {
		t.Errorf("Provider/Kind = %q/%q, want %q/%q (err: %v)", pe.Provider, pe.Kind, provider, kind, err)
	}
	return pe
}
