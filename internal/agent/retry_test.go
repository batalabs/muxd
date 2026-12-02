// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/provider"
)

func TestIsStreamError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"unexpected EOF", io.ErrUnexpectedEOF, true},
		{"connection reset", errors.New("connection reset by peer"), true},
		{"broken pipe", errors.New("write: broken pipe"), true},
		{"transport broken", errors.New("HTTP/1.x transport connection broken"), true},
		{"malformed chunked", errors.New("malformed chunked encoding"), true},
		{"bare LF", errors.New("chunked line ends with bare LF"), true},
		{"invalid chunk", errors.New("invalid byte in chunk length"), true},
		{"reading stream", errors.New("reading stream: connection dropped"), true},
		{"response body closed", errors.New("http2: response body closed"), true},
		{"stream error", errors.New("stream error: stream ID 1; INTERNAL_ERROR"), true},
		{"closed connection", errors.New("use of closed network connection"), true},
		{"auth error", errors.New("401 unauthorized"), false},
		{"generic error", errors.New("something went wrong"), false},
		{"wrapped unexpected EOF", errors.New("stream: unexpected EOF"), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isStreamError(tt.err); got != tt.want {
				t.Errorf("isStreamError(%q) = %v, want %v", tt.err, got, tt.want)
			}
		})
	}
}

func TestSleepWithCancel(t *testing.T) {
	t.Run("completes when not canceled", func(t *testing.T) {
		svc := &Service{}
		// Very short sleep
		if !svc.sleepWithCancel(context.Background(), 1) {
			t.Error("expected sleepWithCancel to return true (completed)")
		}
	})

	t.Run("returns false when canceled", func(t *testing.T) {
		svc := &Service{canceled: true}
		if svc.sleepWithCancel(context.Background(), 1_000_000_000) {
			t.Error("expected sleepWithCancel to return false (canceled)")
		}
	})

	t.Run("returns false when context is done", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		svc := &Service{}
		if svc.sleepWithCancel(ctx, time.Minute) {
			t.Error("expected sleepWithCancel to return false (context done)")
		}
	})
}

// fakeRateLimitThenSuccessServer returns 429 for the first failCount requests
// with retry-after-ms header, then returns a successful SSE response.
func fakeRateLimitThenSuccessServer(t *testing.T, failCount int, retryAfterMs string) *httptest.Server {
	t.Helper()
	var callCount atomic.Int32
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := int(callCount.Add(1))
		if n <= failCount {
			w.Header().Set("Retry-After-Ms", retryAfterMs)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusTooManyRequests)
			json.NewEncoder(w).Encode(map[string]any{
				"error": map[string]any{
					"type":    "rate_limit_error",
					"message": "rate limit exceeded",
				},
			})
			return
		}

		// Success response
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)

		msgStart := map[string]any{
			"type": "message_start",
			"message": map[string]any{
				"usage": map[string]any{"input_tokens": 10, "output_tokens": 0},
			},
		}
		data, _ := json.Marshal(msgStart)
		fmt.Fprintf(w, "data: %s\n\n", data)

		blockStart := map[string]any{
			"type": "content_block_start", "index": 0,
			"content_block": map[string]any{"type": "text", "id": "", "name": ""},
		}
		data, _ = json.Marshal(blockStart)
		fmt.Fprintf(w, "data: %s\n\n", data)

		delta := map[string]any{
			"type": "content_block_delta", "index": 0,
			"delta": map[string]any{"type": "text_delta", "text": "Success after retry"},
		}
		data, _ = json.Marshal(delta)
		fmt.Fprintf(w, "data: %s\n\n", data)

		msgDelta := map[string]any{
			"type":  "message_delta",
			"usage": map[string]any{"output_tokens": 5},
			"delta": map[string]any{"stop_reason": "end_turn"},
		}
		data, _ = json.Marshal(msgDelta)
		fmt.Fprintf(w, "data: %s\n\n", data)
	}))
}

// fakeAlways429Server returns 429 for every request.
func fakeAlways429Server(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After-Ms", "50")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTooManyRequests)
		json.NewEncoder(w).Encode(map[string]any{
			"error": map[string]any{
				"type":    "rate_limit_error",
				"message": "rate limit exceeded",
			},
		})
	}))
}

func TestService_Submit_retryOnRateLimit(t *testing.T) {
	store := newMockStore()
	sess := &domain.Session{ID: domain.NewUUID(), Title: "New Session", Model: "fake-model"}
	store.addSession(sess)

	// Server returns 429 once with retry-after-ms: 100, then succeeds
	server := fakeRateLimitThenSuccessServer(t, 1, "100")
	defer server.Close()

	origURL := provider.TestAPIURL
	provider.TestAPIURL = server.URL
	defer func() { provider.TestAPIURL = origURL }()

	svc := NewService("fake-key", "fake-model", "fake", store, sess, &testAnthropicProvider{})

	var events []Event
	var mu sync.Mutex
	svc.Submit("Hello", func(evt Event) {
		mu.Lock()
		events = append(events, evt)
		mu.Unlock()
	})

	mu.Lock()
	defer mu.Unlock()

	var gotRetrying, gotDelta, gotTurnDone bool
	for _, evt := range events {
		switch evt.Kind {
		case EventRetrying:
			gotRetrying = true
			if evt.RetryAttempt != 1 {
				t.Errorf("expected RetryAttempt=1, got %d", evt.RetryAttempt)
			}
		case EventDelta:
			gotDelta = true
		case EventTurnDone:
			gotTurnDone = true
		case EventError:
			t.Fatalf("unexpected error event: %v", evt.Err)
		}
	}

	if !gotRetrying {
		t.Error("expected EventRetrying event")
	}
	if !gotDelta {
		t.Error("expected delta event after retry")
	}
	if !gotTurnDone {
		t.Error("expected turnDone event after retry")
	}
}

func TestService_Submit_nonRetryableError(t *testing.T) {
	store := newMockStore()
	sess := &domain.Session{ID: domain.NewUUID(), Title: "New Session", Model: "fake-model"}
	store.addSession(sess)

	// Server returns 400 (not retryable)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]any{
			"error": map[string]any{
				"type":    "invalid_request_error",
				"message": "bad request",
			},
		})
	}))
	defer server.Close()

	origURL := provider.TestAPIURL
	provider.TestAPIURL = server.URL
	defer func() { provider.TestAPIURL = origURL }()

	svc := NewService("fake-key", "fake-model", "fake", store, sess, &testAnthropicProvider{})

	var events []Event
	var mu sync.Mutex
	svc.Submit("Hello", func(evt Event) {
		mu.Lock()
		events = append(events, evt)
		mu.Unlock()
	})

	mu.Lock()
	defer mu.Unlock()

	var gotRetrying, gotError bool
	for _, evt := range events {
		switch evt.Kind {
		case EventRetrying:
			gotRetrying = true
		case EventError:
			gotError = true
			if !strings.Contains(evt.Err.Error(), "invalid_request_error") {
				t.Errorf("expected invalid_request_error in error, got: %v", evt.Err)
			}
		}
	}

	if gotRetrying {
		t.Error("should not retry non-retryable errors")
	}
	if !gotError {
		t.Error("expected error event for non-retryable error")
	}
}

func TestService_Submit_retryExhausted(t *testing.T) {
	store := newMockStore()
	sess := &domain.Session{ID: domain.NewUUID(), Title: "New Session", Model: "fake-model"}
	store.addSession(sess)

	// Server always returns 429
	server := fakeAlways429Server(t)
	defer server.Close()

	origURL := provider.TestAPIURL
	provider.TestAPIURL = server.URL
	defer func() { provider.TestAPIURL = origURL }()

	svc := NewService("fake-key", "fake-model", "fake", store, sess, &testAnthropicProvider{})

	var events []Event
	var mu sync.Mutex
	svc.Submit("Hello", func(evt Event) {
		mu.Lock()
		events = append(events, evt)
		mu.Unlock()
	})

	mu.Lock()
	defer mu.Unlock()

	retryCount := 0
	var gotError bool
	for _, evt := range events {
		switch evt.Kind {
		case EventRetrying:
			retryCount++
		case EventError:
			gotError = true
			if !strings.Contains(evt.Err.Error(), "rate_limit_error") {
				t.Errorf("expected rate_limit_error in final error, got: %v", evt.Err)
			}
		}
	}

	if retryCount != maxRetries {
		t.Errorf("expected %d retry events, got %d", maxRetries, retryCount)
	}
	if !gotError {
		t.Error("expected error event after exhausting retries")
	}
}

func TestService_SubmitContext_parentCancelIsNotRetried(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	var calls atomic.Int32
	svc := &Service{
		apiKey:  "k",
		modelID: "stub",
		prov: &funcProvider{stream: func(streamCtx context.Context, _ []domain.TranscriptMessage) ([]domain.ContentBlock, string, provider.Usage, error) {
			calls.Add(1)
			cancel() // the caller goes away mid-request
			<-streamCtx.Done()
			return nil, "", provider.Usage{}, fmt.Errorf("sending request: %w", streamCtx.Err())
		}},
	}

	runWithTimeout(t, time.Second, func() {
		svc.SubmitContext(ctx, "hi", func(Event) {})
	})
	if got := calls.Load(); got != 1 {
		t.Errorf("provider called %d times, want 1 (no retries after cancel)", got)
	}
}
