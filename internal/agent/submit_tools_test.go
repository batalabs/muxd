// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package agent

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/provider"
	"github.com/batalabs/muxd/internal/tools"
)

func TestService_Submit_toolUseParallel(t *testing.T) {
	store := newMockStore()
	sess := &domain.Session{ID: domain.NewUUID(), Title: "test", Model: "fake"}
	store.addSession(sess)

	// First call returns tool_use, second call returns end_turn
	var callCount atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := int(callCount.Add(1))
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)

		if n == 1 {
			// Return tool_use for list_files (non-sequential tool → parallel path)
			writeSSE(w, "message_start", map[string]any{
				"message": map[string]any{"usage": map[string]any{"input_tokens": 10, "output_tokens": 0}},
			})
			writeSSE(w, "content_block_start", map[string]any{
				"index":         0,
				"content_block": map[string]any{"type": "tool_use", "id": "tu_1", "name": "list_files"},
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
		} else {
			// Second call: return text + end_turn
			writeSSE(w, "message_start", map[string]any{
				"message": map[string]any{"usage": map[string]any{"input_tokens": 20, "output_tokens": 0}},
			})
			writeSSE(w, "content_block_start", map[string]any{
				"index":         0,
				"content_block": map[string]any{"type": "text", "id": "", "name": ""},
			})
			writeSSE(w, "content_block_delta", map[string]any{
				"index": 0,
				"delta": map[string]any{"type": "text_delta", "text": "Here are the files."},
			})
			writeSSE(w, "content_block_stop", map[string]any{"index": 0})
			writeSSE(w, "message_delta", map[string]any{
				"usage": map[string]any{"output_tokens": 10},
				"delta": map[string]any{"stop_reason": "end_turn"},
			})
		}
	}))
	defer server.Close()

	origURL := provider.TestAPIURL
	provider.TestAPIURL = server.URL
	defer func() { provider.TestAPIURL = origURL }()

	svc := NewService("fake-key", "fake", "fake", store, sess, &testAnthropicProvider{})
	svc.Cwd = "."
	// Prevent auto-title from triggering to isolate test to tool flow
	svc.mu.Lock()
	svc.titled = true
	svc.mu.Unlock()

	var events []Event
	var mu sync.Mutex
	svc.Submit("List files in the current directory", func(evt Event) {
		mu.Lock()
		events = append(events, evt)
		mu.Unlock()
	})

	mu.Lock()
	defer mu.Unlock()

	var gotToolStart, gotToolDone, gotTurnDone bool
	for _, evt := range events {
		switch evt.Kind {
		case EventToolStart:
			gotToolStart = true
			if evt.ToolName != "list_files" {
				t.Errorf("expected tool list_files, got %s", evt.ToolName)
			}
		case EventToolDone:
			gotToolDone = true
			if evt.ToolName != "list_files" {
				t.Errorf("expected tool list_files, got %s", evt.ToolName)
			}
		case EventTurnDone:
			gotTurnDone = true
		case EventError:
			t.Fatalf("unexpected error: %v", evt.Err)
		}
	}

	if !gotToolStart {
		t.Error("expected EventToolStart")
	}
	if !gotToolDone {
		t.Error("expected EventToolDone")
	}
	if !gotTurnDone {
		t.Error("expected EventTurnDone")
	}

	// API should have been called twice (tool_use -> end_turn)
	if int(callCount.Load()) != 2 {
		t.Errorf("expected 2 API calls, got %d", callCount.Load())
	}
}

func TestService_Submit_toolUseSequential_askUser(t *testing.T) {
	store := newMockStore()
	sess := &domain.Session{ID: domain.NewUUID(), Title: "test", Model: "fake"}
	store.addSession(sess)

	var callCount atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := int(callCount.Add(1))
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)

		if n == 1 {
			// Return ask_user tool_use (sequential path)
			writeSSE(w, "message_start", map[string]any{
				"message": map[string]any{"usage": map[string]any{"input_tokens": 10, "output_tokens": 0}},
			})
			writeSSE(w, "content_block_start", map[string]any{
				"index":         0,
				"content_block": map[string]any{"type": "tool_use", "id": "tu_ask", "name": "ask_user"},
			})
			writeSSE(w, "content_block_delta", map[string]any{
				"index": 0,
				"delta": map[string]any{"type": "input_json_delta", "partial_json": `{"question":"What is the target?"}`},
			})
			writeSSE(w, "content_block_stop", map[string]any{"index": 0})
			writeSSE(w, "message_delta", map[string]any{
				"usage": map[string]any{"output_tokens": 5},
				"delta": map[string]any{"stop_reason": "tool_use"},
			})
		} else {
			// After receiving user answer, return end_turn
			writeSSE(w, "message_start", map[string]any{
				"message": map[string]any{"usage": map[string]any{"input_tokens": 20, "output_tokens": 0}},
			})
			writeSSE(w, "content_block_start", map[string]any{
				"index":         0,
				"content_block": map[string]any{"type": "text", "id": "", "name": ""},
			})
			writeSSE(w, "content_block_delta", map[string]any{
				"index": 0,
				"delta": map[string]any{"type": "text_delta", "text": "Got it, thanks!"},
			})
			writeSSE(w, "content_block_stop", map[string]any{"index": 0})
			writeSSE(w, "message_delta", map[string]any{
				"usage": map[string]any{"output_tokens": 8},
				"delta": map[string]any{"stop_reason": "end_turn"},
			})
		}
	}))
	defer server.Close()

	origURL := provider.TestAPIURL
	provider.TestAPIURL = server.URL
	defer func() { provider.TestAPIURL = origURL }()

	svc := NewService("fake-key", "fake", "fake", store, sess, &testAnthropicProvider{})
	svc.Cwd = "/tmp"
	// Prevent auto-title from triggering to isolate test to tool flow
	svc.mu.Lock()
	svc.titled = true
	svc.mu.Unlock()

	var events []Event
	var mu sync.Mutex
	svc.Submit("Help me configure", func(evt Event) {
		mu.Lock()
		events = append(events, evt)
		mu.Unlock()

		// Respond to ask_user
		if evt.Kind == EventAskUser {
			evt.AskResponse <- "production"
		}
	})

	mu.Lock()
	defer mu.Unlock()

	var gotAskUser, gotToolDone, gotTurnDone bool
	for _, evt := range events {
		switch evt.Kind {
		case EventAskUser:
			gotAskUser = true
			if evt.AskPrompt != "What is the target?" {
				t.Errorf("expected 'What is the target?', got %q", evt.AskPrompt)
			}
		case EventToolDone:
			gotToolDone = true
			if evt.ToolName == "ask_user" && evt.ToolResult != "production" {
				t.Errorf("expected ask_user result='production', got %q", evt.ToolResult)
			}
		case EventTurnDone:
			gotTurnDone = true
		case EventError:
			t.Fatalf("unexpected error: %v", evt.Err)
		}
	}

	if !gotAskUser {
		t.Error("expected EventAskUser")
	}
	if !gotToolDone {
		t.Error("expected EventToolDone for ask_user")
	}
	if !gotTurnDone {
		t.Error("expected EventTurnDone")
	}
}

// stubPanickyProvider returns two parallel tool_use blocks on turn 1:
// hub_discovery (which will panic via the injected hubDiscovery func) and
// todo_read (a normal built-in). On turn 2 it ends the turn.
type stubPanickyProvider struct{ turn int }

func TestAgent_ParallelToolPanic_DoesNotCrashLoop(t *testing.T) {
	// hubDiscovery is called by the hub_discovery built-in tool.
	// Setting it to a panicking function verifies that the goroutine's
	// defer recover() converts the panic into an error tool_result and
	// lets the agent loop continue.
	svc := &Service{
		apiKey:  "k",
		modelID: "stub",
		prov:    &stubPanickyProvider{},
		hubDiscovery: func(context.Context, string) ([]tools.HubNodeInfo, error) {
			panic("simulated tool panic for F-027")
		},
	}

	var sawTurnDone bool
	var sawErrorResult bool

	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("agent crashed on tool panic: %v", r)
		}
	}()

	svc.Submit("hi", func(e Event) {
		switch e.Kind {
		case EventTurnDone:
			sawTurnDone = true
		case EventToolDone:
			if e.ToolIsError && e.ToolName == "hub_discovery" {
				sawErrorResult = true
			}
		}
	})

	if !sawTurnDone {
		t.Fatalf("turn did not complete after panic")
	}
	if !sawErrorResult {
		t.Fatalf("did not receive EventToolDone with IsError=true for the panicking tool")
	}
}

// ---------------------------------------------------------------------------
// Panic recovery test (F-027)
// ---------------------------------------------------------------------------

func (s *stubPanickyProvider) Name() string { return "stub-panicky" }
func (s *stubPanickyProvider) FetchModels(string) ([]domain.APIModelInfo, error) {
	return nil, nil
}
func (s *stubPanickyProvider) StreamMessage(
	_ context.Context, _, _ string,
	_ []domain.TranscriptMessage, _ []provider.ToolSpec, _ string,
	_ provider.StreamCallbacks,
) ([]domain.ContentBlock, string, provider.Usage, error) {
	s.turn++
	if s.turn == 1 {
		return []domain.ContentBlock{
			{Type: "tool_use", ToolUseID: "t1", ToolName: "hub_discovery", ToolInput: map[string]any{"action": "list_workers"}},
			{Type: "tool_use", ToolUseID: "t2", ToolName: "todo_read", ToolInput: map[string]any{}},
		}, "tool_use", provider.Usage{InputTokens: 1, OutputTokens: 1}, nil
	}
	return []domain.ContentBlock{{Type: "text", Text: "done"}}, "end_turn", provider.Usage{InputTokens: 1, OutputTokens: 1}, nil
}

func TestService_SubmitContext_cancelWhileWaitingForUser(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	svc := &Service{
		apiKey:  "k",
		modelID: "stub",
		prov: &funcProvider{stream: func(context.Context, []domain.TranscriptMessage) ([]domain.ContentBlock, string, provider.Usage, error) {
			return []domain.ContentBlock{
				{Type: "tool_use", ToolUseID: "ask1", ToolName: "ask_user", ToolInput: map[string]any{"question": "?"}},
			}, "tool_use", provider.Usage{InputTokens: 1, OutputTokens: 1}, nil
		}},
	}

	runWithTimeout(t, 2*time.Second, func() {
		svc.SubmitContext(ctx, "hi", func(e Event) {
			if e.Kind == EventAskUser {
				cancel() // the caller goes away instead of answering
			}
		})
	})
}
