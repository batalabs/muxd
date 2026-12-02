// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/provider"
)

func TestService_Submit_loopLimit(t *testing.T) {
	store := newMockStore()
	sess := &domain.Session{ID: domain.NewUUID(), Title: "test", Model: "fake"}
	store.addSession(sess)

	// Server always returns tool_use to force infinite loop
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)

		writeSSE(w, "message_start", map[string]any{
			"message": map[string]any{"usage": map[string]any{"input_tokens": 10, "output_tokens": 0}},
		})
		writeSSE(w, "content_block_start", map[string]any{
			"index":         0,
			"content_block": map[string]any{"type": "tool_use", "id": "tu_loop", "name": "list_files"},
		})
		writeSSE(w, "content_block_delta", map[string]any{
			"index": 0,
			"delta": map[string]any{"type": "input_json_delta", "partial_json": `{"path":"."}`},
		})
		writeSSE(w, "content_block_stop", map[string]any{"index": 0})
		writeSSE(w, "message_delta", map[string]any{
			"usage": map[string]any{"output_tokens": 5},
			"delta": map[string]any{"stop_reason": "tool_use"},
		})
	}))
	defer server.Close()

	origURL := provider.TestAPIURL
	provider.TestAPIURL = server.URL
	defer func() { provider.TestAPIURL = origURL }()

	svc := NewService("fake-key", "fake", "fake", store, sess, &testAnthropicProvider{})
	svc.Cwd = "."
	// Prevent auto-title from triggering to isolate test to loop limit
	svc.mu.Lock()
	svc.titled = true
	svc.mu.Unlock()

	var events []Event
	var mu sync.Mutex
	svc.Submit("Loop forever", func(evt Event) {
		mu.Lock()
		events = append(events, evt)
		mu.Unlock()
	})

	mu.Lock()
	defer mu.Unlock()

	var gotLimitError bool
	for _, evt := range events {
		if evt.Kind == EventError && strings.Contains(evt.Err.Error(), "loop limit exceeded") {
			gotLimitError = true
		}
	}
	if !gotLimitError {
		t.Error("expected loop limit exceeded error")
	}
}

func TestService_Submit_persistsErrorMessage(t *testing.T) {
	st := newMockStore()
	sess := &domain.Session{ID: domain.NewUUID(), Title: "test", Model: "fake"}
	st.addSession(sess)

	// Return a non-retryable error
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]any{
			"error": map[string]any{
				"type":    "invalid_request_error",
				"message": "bad model",
			},
		})
	}))
	defer server.Close()

	origURL := provider.TestAPIURL
	provider.TestAPIURL = server.URL
	defer func() { provider.TestAPIURL = origURL }()

	svc := NewService("fake-key", "fake", "fake", st, sess, &testAnthropicProvider{})
	svc.Cwd = "/tmp"
	// Prevent auto-title from triggering to isolate test to error handling
	svc.mu.Lock()
	svc.titled = true
	svc.mu.Unlock()

	svc.Submit("Hello", func(evt Event) {})

	// Verify error message was persisted
	msgs, _ := st.GetMessages(sess.ID)
	if len(msgs) < 2 {
		t.Fatalf("expected at least 2 messages (user+error), got %d", len(msgs))
	}
	lastMsg := msgs[len(msgs)-1]
	if lastMsg.Role != "assistant" {
		t.Errorf("expected last message role=assistant, got %s", lastMsg.Role)
	}
	if !strings.HasPrefix(lastMsg.Content, "Error:") {
		t.Errorf("expected error message, got %q", lastMsg.Content)
	}
}

func TestService_Submit_autoTitle(t *testing.T) {
	t.Run("title after first exchange", func(t *testing.T) {
		st := newMockStore()
		sess := &domain.Session{ID: domain.NewUUID(), Title: "New Session", Model: "fake"}
		st.addSession(sess)

		server := fakeSSEServer(t, []domain.ContentBlock{
			{Type: "text", Text: "Response text"},
		}, "end_turn", 100, 50)
		defer server.Close()

		origURL := provider.TestAPIURL
		provider.TestAPIURL = server.URL
		defer func() { provider.TestAPIURL = origURL }()

		svc := NewService("fake-key", "fake", "fake", st, sess, &testAnthropicProvider{})
		svc.Cwd = "/tmp"

		var gotTitled bool
		var mu sync.Mutex

		// After first user message and assistant response, title should fire
		svc.Submit("First question", func(evt Event) {
			mu.Lock()
			defer mu.Unlock()
			if evt.Kind == EventTitled {
				gotTitled = true
			}
		})

		mu.Lock()
		if !gotTitled {
			t.Error("expected EventTitled after first complete exchange")
		}
		mu.Unlock()

		// Title is already set, so subsequent messages should not retitle
		gotTitled = false
		svc.Submit("Second question", func(evt Event) {
			mu.Lock()
			defer mu.Unlock()
			if evt.Kind == EventTitled {
				gotTitled = true
			}
		})

		mu.Lock()
		if gotTitled {
			t.Error("did not expect second EventTitled after already titled")
		}
		if sess.Title == "New Session" || sess.Title == "" {
			t.Errorf("expected title to be updated, got %q", sess.Title)
		}
		mu.Unlock()
	})

	t.Run("still titles after multiple messages", func(t *testing.T) {
		st := newMockStore()
		sess := &domain.Session{ID: domain.NewUUID(), Title: "New Session", Model: "fake"}
		st.addSession(sess)

		server := fakeSSEServer(t, []domain.ContentBlock{
			{Type: "text", Text: "Response text"},
		}, "end_turn", 100, 50)
		defer server.Close()

		origURL := provider.TestAPIURL
		provider.TestAPIURL = server.URL
		defer func() { provider.TestAPIURL = origURL }()

		svc := NewService("fake-key", "fake", "fake", st, sess, &testAnthropicProvider{})
		svc.Cwd = "/tmp"

		var gotTitled bool
		var mu sync.Mutex
		onEvent := func(evt Event) {
			mu.Lock()
			defer mu.Unlock()
			if evt.Kind == EventTitled {
				gotTitled = true
			}
		}

		// After first exchange
		svc.Submit("First question", onEvent)

		mu.Lock()
		if !gotTitled {
			t.Error("expected EventTitled after first exchange")
		}
		if sess.Title == "New Session" || sess.Title == "" {
			t.Errorf("expected title to be updated, got %q", sess.Title)
		}
		mu.Unlock()
	})
}

// ---------------------------------------------------------------------------
// SSE helper
// ---------------------------------------------------------------------------

func writeSSE(w http.ResponseWriter, eventType string, payload map[string]any) {
	payload["type"] = eventType
	data, _ := json.Marshal(payload)
	fmt.Fprintf(w, "data: %s\n\n", data)
}

func TestService_Submit_emptyResponsesStopWithoutDeadlock(t *testing.T) {
	svc := &Service{
		apiKey:  "k",
		modelID: "stub",
		prov: &funcProvider{stream: func(context.Context, []domain.TranscriptMessage) ([]domain.ContentBlock, string, provider.Usage, error) {
			return nil, "tool_use", provider.Usage{InputTokens: 1, OutputTokens: 1}, nil
		}},
	}

	var mu sync.Mutex
	var gotErr error
	runWithTimeout(t, 5*time.Second, func() {
		svc.Submit("hi", func(e Event) {
			if e.Kind == EventError {
				mu.Lock()
				gotErr = e.Err
				mu.Unlock()
			}
		})
	})

	mu.Lock()
	defer mu.Unlock()
	if gotErr == nil || !strings.Contains(gotErr.Error(), "consecutive empty responses") {
		t.Fatalf("expected empty-response error, got %v", gotErr)
	}
	if svc.IsRunning() {
		t.Error("service still marked running after Submit returned")
	}
}

func TestService_Submit_tokenCapCountsCurrentTurnOnly(t *testing.T) {
	tests := []struct {
		name      string
		priorIn   int
		priorOut  int
		limit     int
		wantLimit bool
	}{
		{name: "prior session usage does not count against the turn", priorIn: 90000, priorOut: 10000, limit: 5000, wantLimit: false},
		{name: "usage in this turn over the limit is stopped", priorIn: 0, priorOut: 0, limit: 15, wantLimit: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			svc := &Service{
				apiKey:           "k",
				modelID:          "stub",
				inputTokens:      tc.priorIn,
				outputTokens:     tc.priorOut,
				maxTokensPerTurn: tc.limit,
				prov: &funcProvider{stream: func(context.Context, []domain.TranscriptMessage) ([]domain.ContentBlock, string, provider.Usage, error) {
					return []domain.ContentBlock{{Type: "text", Text: "ok"}}, "end_turn", provider.Usage{InputTokens: 10, OutputTokens: 10}, nil
				}},
			}
			hitLimit := false
			svc.Submit("hi", func(e Event) {
				if e.Kind == EventError && strings.Contains(e.Err.Error(), "token limit exceeded") {
					hitLimit = true
				}
			})
			if hitLimit != tc.wantLimit {
				t.Fatalf("hit token limit = %v, want %v", hitLimit, tc.wantLimit)
			}
		})
	}
}
