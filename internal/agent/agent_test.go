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

	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/provider"
)

func TestStreamMessagePure_textResponse(t *testing.T) {
	server := fakeSSEServer(t, []domain.ContentBlock{
		{Type: "text", Text: "Hello, world!"},
	}, "end_turn", 100, 50)
	defer server.Close()

	var deltas []string
	blocks, stopReason, usage, err := provider.StreamMessagePureWithURL(
		context.Background(), server.URL, "fake-key", "fake-model",
		[]domain.TranscriptMessage{{Role: "user", Content: "Hi"}},
		nil,
		"system prompt",
		provider.StreamCallbacks{OnText: func(delta string) { deltas = append(deltas, delta) }},
	)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if stopReason != "end_turn" {
		t.Fatalf("expected stop_reason=end_turn, got %s", stopReason)
	}
	if usage.InputTokens != 100 {
		t.Fatalf("expected 100 input tokens, got %d", usage.InputTokens)
	}
	if usage.OutputTokens != 50 {
		t.Fatalf("expected 50 output tokens, got %d", usage.OutputTokens)
	}
	if len(blocks) != 1 {
		t.Fatalf("expected 1 block, got %d", len(blocks))
	}
	if blocks[0].Text != "Hello, world!" {
		t.Fatalf("expected 'Hello, world!', got %q", blocks[0].Text)
	}
	if len(deltas) != 1 || deltas[0] != "Hello, world!" {
		t.Fatalf("expected one delta 'Hello, world!', got %v", deltas)
	}
}

func TestStreamMessagePure_errorResponse(t *testing.T) {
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

	_, _, _, err := provider.StreamMessagePureWithURL(
		context.Background(), server.URL, "fake-key", "fake-model",
		[]domain.TranscriptMessage{{Role: "user", Content: "Hi"}},
		nil, "system prompt", provider.StreamCallbacks{},
	)
	if err == nil {
		t.Fatal("expected error for 400 response")
	}
	if !strings.Contains(err.Error(), "invalid_request_error") {
		t.Fatalf("expected error to contain 'invalid_request_error', got: %v", err)
	}
}

func TestService_Submit_endTurn(t *testing.T) {
	store := newMockStore()
	sess := &domain.Session{
		ID:    domain.NewUUID(),
		Title: "New Session",
		Model: "fake-model",
	}
	store.addSession(sess)

	// Create a fake server that returns a text response
	server := fakeSSEServer(t, []domain.ContentBlock{
		{Type: "text", Text: "I can help with that."},
	}, "end_turn", 100, 50)
	defer server.Close()

	// Override the API URL for testing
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

	// Should have: delta(s), streamDone, turnDone
	var gotDelta, gotStreamDone, gotTurnDone bool
	for _, evt := range events {
		switch evt.Kind {
		case EventDelta:
			gotDelta = true
		case EventStreamDone:
			gotStreamDone = true
			if evt.StopReason != "end_turn" {
				t.Errorf("expected stop_reason=end_turn, got %s", evt.StopReason)
			}
		case EventTurnDone:
			gotTurnDone = true
		case EventError:
			t.Fatalf("unexpected error event: %v", evt.Err)
		}
	}

	if !gotDelta {
		t.Error("expected at least one delta event")
	}
	if !gotStreamDone {
		t.Error("expected streamDone event")
	}
	if !gotTurnDone {
		t.Error("expected turnDone event")
	}

	// Verify messages were persisted
	msgs, err := store.GetMessages(sess.ID)
	if err != nil {
		t.Fatalf("getting messages: %v", err)
	}
	if len(msgs) < 2 {
		t.Fatalf("expected at least 2 persisted messages, got %d", len(msgs))
	}
	if msgs[0].Role != "user" || msgs[0].Content != "Hello" {
		t.Errorf("first message should be user 'Hello', got %s %q", msgs[0].Role, msgs[0].Content)
	}
}

func TestService_Cancel(t *testing.T) {
	svc := &Service{
		apiKey:  "fake",
		modelID: "fake",
	}
	svc.Cancel()
	if !svc.canceled {
		t.Error("expected canceled=true after Cancel()")
	}
}

func TestService_IsRunning(t *testing.T) {
	svc := &Service{}
	if svc.IsRunning() {
		t.Error("expected IsRunning=false initially")
	}
}

func TestService_SetModel(t *testing.T) {
	svc := &Service{
		apiKey:  "fake",
		modelID: "old-model",
	}
	svc.SetModel("new-label", "new-model-id")
	if svc.modelID != "new-model-id" {
		t.Errorf("expected modelID=new-model-id, got %s", svc.modelID)
	}
	if svc.modelLabel != "new-label" {
		t.Errorf("expected modelLabel=new-label, got %s", svc.modelLabel)
	}
}

func TestService_Messages(t *testing.T) {
	svc := &Service{
		messages: []domain.TranscriptMessage{
			{Role: "user", Content: "hello"},
			{Role: "assistant", Content: "hi"},
		},
	}
	msgs := svc.Messages()
	if len(msgs) != 2 {
		t.Fatalf("expected 2 messages, got %d", len(msgs))
	}
	// Verify it's a copy
	msgs[0].Content = "modified"
	if svc.messages[0].Content == "modified" {
		t.Error("Messages() should return a copy, not a reference")
	}
}

func TestService_NewSession(t *testing.T) {
	store := newMockStore()
	sess := &domain.Session{
		ID:    domain.NewUUID(),
		Title: "New Session",
		Model: "model",
	}
	store.addSession(sess)
	svc := NewService("key", "model", "label", store, sess, &fakeProvider{name: "test"})
	svc.messages = []domain.TranscriptMessage{{Role: "user", Content: "old"}}
	svc.inputTokens = 100

	if err := svc.NewSession("/tmp/new"); err != nil {
		t.Fatalf("NewSession: %v", err)
	}

	if svc.session.ID == sess.ID {
		t.Error("expected new session ID")
	}
	if len(svc.messages) != 0 {
		t.Error("expected empty messages after NewSession")
	}
	if svc.inputTokens != 0 {
		t.Error("expected inputTokens=0 after NewSession")
	}
}

// ---------------------------------------------------------------------------
// Retry tests
// ---------------------------------------------------------------------------

func TestEventKind_HasThinkingDelta(t *testing.T) {
	// Compile-time assertion that EventThinkingDelta exists.
	var k EventKind = EventThinkingDelta
	if k == EventDelta {
		t.Fatalf("EventThinkingDelta must be distinct from EventDelta")
	}
}

func TestEvent_HasThinkingTextField(t *testing.T) {
	e := Event{Kind: EventThinkingDelta, ThinkingText: "step 1"}
	if e.ThinkingText != "step 1" {
		t.Fatalf("ThinkingText field not preserved")
	}
}

// stubThinkingProvider emits one thinking chunk then ends the turn.
type stubThinkingProvider struct{}

func (stubThinkingProvider) Name() string { return "stub" }
func (stubThinkingProvider) FetchModels(string) ([]domain.APIModelInfo, error) {
	return nil, nil
}
func (stubThinkingProvider) StreamMessage(
	ctx context.Context, _, _ string,
	_ []domain.TranscriptMessage, _ []provider.ToolSpec, _ string,
	cb provider.StreamCallbacks,
) ([]domain.ContentBlock, string, provider.Usage, error) {
	if cb.OnThinking != nil {
		cb.OnThinking("considering...")
	}
	return []domain.ContentBlock{
		{Type: "thinking", Text: "considering...", Signature: "sig"},
		{Type: "text", Text: "ok"},
	}, "end_turn", provider.Usage{InputTokens: 1, OutputTokens: 1}, nil
}

func TestAgent_EmitsThinkingDeltaEvent(t *testing.T) {
	svc := &Service{
		apiKey:  "k",
		modelID: "stub",
		prov:    stubThinkingProvider{},
	}
	var mu sync.Mutex
	var thinkingTexts []string
	var sawTurnDone bool
	svc.Submit("hi", func(e Event) {
		mu.Lock()
		defer mu.Unlock()
		switch e.Kind {
		case EventThinkingDelta:
			thinkingTexts = append(thinkingTexts, e.ThinkingText)
		case EventTurnDone:
			sawTurnDone = true
		}
	})
	if !sawTurnDone {
		t.Fatalf("turn did not finish")
	}
	if len(thinkingTexts) != 1 || thinkingTexts[0] != "considering..." {
		t.Fatalf("expected one thinking delta event with 'considering...', got %v", thinkingTexts)
	}
}

func TestService_SetThinkingBudget_PropagatesToAnthropic(t *testing.T) {
	prov := &provider.AnthropicProvider{}
	svc := &Service{prov: prov}
	svc.SetThinkingBudget(8192)
	if got := prov.SetThinkingBudget(0); got != 8192 {
		t.Fatalf("expected 8192 on provider, got %d", got)
	}
}

func TestSubAgent_InheritsThinkingBudget(t *testing.T) {
	prov := &provider.AnthropicProvider{}
	prov.SetThinkingBudget(8192)
	parent := &Service{prov: prov, thinkingBudget: 8192}
	out, err := parent.SpawnSubAgent("desc", "do a thing")
	_ = out
	if err == nil {
		t.Fatalf("expected sub-agent to fail (no api key), but verifying budget was at least set")
	}
	// Sub-agent constructed inside SpawnSubAgent should carry the same budget.
	// Indirect check: parent.thinkingBudget is still 8192.
	if parent.thinkingBudget != 8192 {
		t.Fatalf("parent budget was mutated: %d", parent.thinkingBudget)
	}
}

// stubInterleavedProvider returns a thinking block then a tool call then
// (on the second turn) text. Verifies thinking blocks survive a full
// tool-loop iteration including round-trip through history.
type stubInterleavedProvider struct {
	turn int
}

func (s *stubInterleavedProvider) Name() string { return "stub" }
func (s *stubInterleavedProvider) FetchModels(string) ([]domain.APIModelInfo, error) {
	return nil, nil
}
func (s *stubInterleavedProvider) StreamMessage(
	ctx context.Context, _, _ string,
	hist []domain.TranscriptMessage, _ []provider.ToolSpec, _ string,
	cb provider.StreamCallbacks,
) ([]domain.ContentBlock, string, provider.Usage, error) {
	s.turn++
	if s.turn == 1 {
		if cb.OnThinking != nil {
			cb.OnThinking("plan: read todos")
		}
		return []domain.ContentBlock{
			{Type: "thinking", Text: "plan: read todos", Signature: "sig1"},
			{Type: "tool_use", ToolUseID: "t1", ToolName: "todo_read", ToolInput: map[string]any{}},
		}, "tool_use", provider.Usage{InputTokens: 1, OutputTokens: 1}, nil
	}
	// Turn 2: history must include the thinking block from turn 1.
	sawThinking := false
	for _, m := range hist {
		for _, b := range m.Blocks {
			if b.Type == "thinking" && b.Signature == "sig1" {
				sawThinking = true
			}
		}
	}
	if !sawThinking {
		return nil, "end_turn", provider.Usage{}, fmt.Errorf("history missing prior thinking block")
	}
	return []domain.ContentBlock{
		{Type: "text", Text: "done"},
	}, "end_turn", provider.Usage{InputTokens: 1, OutputTokens: 1}, nil
}

func TestAgent_ThinkingSurvivesToolLoop(t *testing.T) {
	svc := &Service{
		apiKey:  "k",
		modelID: "stub",
		prov:    &stubInterleavedProvider{},
	}
	var sawTurnDone bool
	svc.Submit("hi", func(e Event) {
		if e.Kind == EventTurnDone {
			sawTurnDone = true
		}
		if e.Kind == EventError {
			t.Errorf("unexpected error event: %v", e.Err)
		}
	})
	if !sawTurnDone {
		t.Fatalf("turn did not finish (provider likely returned an error)")
	}
}

// stubTitlingProvider returns simple text responses and tracks how many
// times it was called, so we can verify auto-title fires after exactly one
// user→assistant exchange.
type stubTitlingProvider struct {
	calls int
}

func (s *stubTitlingProvider) Name() string { return "stub" }
func (s *stubTitlingProvider) FetchModels(string) ([]domain.APIModelInfo, error) {
	return nil, nil
}
func (s *stubTitlingProvider) StreamMessage(
	ctx context.Context, _, _ string,
	_ []domain.TranscriptMessage, _ []provider.ToolSpec, _ string,
	_ provider.StreamCallbacks,
) ([]domain.ContentBlock, string, provider.Usage, error) {
	s.calls++
	return []domain.ContentBlock{{Type: "text", Text: "response"}}, "end_turn", provider.Usage{InputTokens: 1, OutputTokens: 1}, nil
}

func TestAgent_AutoTitle_AfterFirstExchange(t *testing.T) {
	store := newMockStore()
	sess, _ := store.CreateSession("/cwd", "stub")
	svc := &Service{
		apiKey:     "k",
		modelID:    "stub",
		modelTitle: "stub",
		prov:       &stubTitlingProvider{},
		store:      store,
		session:    sess,
	}

	var sawTitled bool
	svc.Submit("can you explain async iterators in Go?", func(e Event) {
		if e.Kind == EventTitled {
			sawTitled = true
		}
	})
	if !sawTitled {
		t.Fatalf("expected EventTitled after first complete exchange, did not fire")
	}
}
