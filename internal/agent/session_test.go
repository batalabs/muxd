// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package agent

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/provider"
)

func TestService_Session(t *testing.T) {
	sess := &domain.Session{ID: "sess-1", Title: "test"}
	svc := &Service{session: sess}
	got := svc.Session()
	if got != sess {
		t.Errorf("expected session pointer %p, got %p", sess, got)
	}
}

func TestService_SetProvider(t *testing.T) {
	svc := &Service{apiKey: "old-key"}
	fake := &fakeProvider{name: "test-prov"}
	svc.SetProvider(fake, "new-key")
	if svc.apiKey != "new-key" {
		t.Errorf("expected apiKey=new-key, got %s", svc.apiKey)
	}
	if svc.prov == nil {
		t.Error("expected provider to be set")
	}
	if svc.prov.Name() != "test-prov" {
		t.Errorf("expected provider name test-prov, got %s", svc.prov.Name())
	}
}

func TestService_Resume_noStore(t *testing.T) {
	svc := &Service{}
	if err := svc.Resume(); err == nil {
		t.Error("expected error when store is nil")
	}
}

func TestService_Resume_noSession(t *testing.T) {
	svc := &Service{store: newMockStore()}
	if err := svc.Resume(); err == nil {
		t.Error("expected error when session is nil")
	}
}

func TestService_Resume_loadsAllMessages(t *testing.T) {
	st := newMockStore()
	sess := &domain.Session{ID: "sess-resume", Title: "test"}
	st.addSession(sess)
	// Pre-populate messages
	st.messages["sess-resume"] = []domain.TranscriptMessage{
		{Role: "user", Content: "hello"},
		{Role: "assistant", Content: "hi there"},
	}

	svc := NewService("key", "model", "label", st, sess, &fakeProvider{name: "test"})
	if err := svc.Resume(); err != nil {
		t.Fatalf("Resume: %v", err)
	}

	msgs := svc.Messages()
	if len(msgs) != 2 {
		t.Fatalf("expected 2 messages, got %d", len(msgs))
	}
	if msgs[0].Content != "hello" {
		t.Errorf("expected first msg=hello, got %q", msgs[0].Content)
	}
	if !svc.titled {
		t.Error("expected titled=true after resuming non-empty session")
	}
}

func TestService_Resume_withCompaction(t *testing.T) {
	st := &compactionMockStore{
		mockStore:         newMockStore(),
		compactionSummary: "## Summary\nDid stuff",
		compactionCutoff:  5,
	}
	sess := &domain.Session{ID: "sess-comp", Title: "test"}
	st.addSession(sess)
	// Tail messages (after cutoff)
	st.messages["sess-comp"] = []domain.TranscriptMessage{
		{Role: "user", Content: "continue please"},
		{Role: "assistant", Content: "sure thing"},
	}

	svc := NewService("key", "model", "label", st, sess, &fakeProvider{name: "test"})
	if err := svc.Resume(); err != nil {
		t.Fatalf("Resume: %v", err)
	}

	msgs := svc.Messages()
	// Should be: summary (user) + ack (assistant) + 2 tail messages = 4
	if len(msgs) != 4 {
		t.Fatalf("expected 4 messages, got %d", len(msgs))
	}
	if msgs[0].Role != "user" || msgs[1].Role != "assistant" {
		t.Error("expected summary+ack pair at start")
	}
	if msgs[2].Content != "continue please" {
		t.Errorf("expected tail messages, got %q", msgs[2].Content)
	}
	if !svc.titled {
		t.Error("expected titled=true after compacted resume")
	}
}

func TestService_NewSession_noStore(t *testing.T) {
	svc := &Service{}
	if err := svc.NewSession("/tmp"); err == nil {
		t.Error("expected error when store is nil")
	}
}

func TestService_SetModel_persistsToStore(t *testing.T) {
	st := newMockStore()
	sess := &domain.Session{ID: "sess-model", Title: "test", Model: "old"}
	st.addSession(sess)

	svc := NewService("key", "old", "Old", st, sess, &fakeProvider{name: "test"})
	svc.SetModel("New", "new-model")

	st.mu.Lock()
	stored := st.sessions["sess-model"]
	st.mu.Unlock()

	if stored.Model != "new-model" {
		t.Errorf("expected persisted model=new-model, got %s", stored.Model)
	}
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

// fakeProvider implements provider.Provider for testing.
type fakeProvider struct {
	name string
}

func (f *fakeProvider) Name() string { return f.name }
func (f *fakeProvider) StreamMessage(ctx context.Context, apiKey, modelID string, msgs []domain.TranscriptMessage, tools []provider.ToolSpec, system string, callbacks provider.StreamCallbacks) ([]domain.ContentBlock, string, provider.Usage, error) {
	return nil, "end_turn", provider.Usage{}, nil
}
func (f *fakeProvider) FetchModels(apiKey string) ([]domain.APIModelInfo, error) {
	return nil, nil
}

// errorProvider implements provider.Provider and always returns an error.
// Used by tests that need the provider call to fail (e.g., canceled-before-loop).
type errorProvider struct{}

func (p *errorProvider) Name() string { return "error" }
func (p *errorProvider) StreamMessage(ctx context.Context, apiKey, modelID string, msgs []domain.TranscriptMessage, tools []provider.ToolSpec, system string, callbacks provider.StreamCallbacks) ([]domain.ContentBlock, string, provider.Usage, error) {
	return nil, "", provider.Usage{}, fmt.Errorf("canceled")
}
func (p *errorProvider) FetchModels(apiKey string) ([]domain.APIModelInfo, error) {
	return nil, nil
}

// compactionMockStore wraps mockStore to return compaction data.
type compactionMockStore struct {
	*mockStore
	compactionSummary string
	compactionCutoff  int
}

// toolCapturingProvider records the tools passed to StreamMessage.
type toolCapturingProvider struct {
	capturedTools []provider.ToolSpec
	once          sync.Once
}

func (p *toolCapturingProvider) Name() string { return "tool-capture" }
func (p *toolCapturingProvider) StreamMessage(ctx context.Context, apiKey, modelID string, msgs []domain.TranscriptMessage, tools []provider.ToolSpec, system string, callbacks provider.StreamCallbacks) ([]domain.ContentBlock, string, provider.Usage, error) {
	p.once.Do(func() {
		p.capturedTools = make([]provider.ToolSpec, len(tools))
		copy(p.capturedTools, tools)
	})
	return []domain.ContentBlock{{Type: "text", Text: "done"}}, "end_turn", provider.Usage{InputTokens: 10, OutputTokens: 5}, nil
}
func (p *toolCapturingProvider) FetchModels(apiKey string) ([]domain.APIModelInfo, error) {
	return nil, nil
}

func (s *compactionMockStore) LatestCompaction(sessionID string) (string, string, int, error) {
	if s.compactionCutoff > 0 {
		return s.compactionSummary, "text", s.compactionCutoff, nil
	}
	return "", "text", 0, fmt.Errorf("no compaction")
}

func (s *compactionMockStore) GetMessagesAfterSequence(sessionID string, afterSequence int) ([]domain.TranscriptMessage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.messages[sessionID], nil
}

// ---------------------------------------------------------------------------
// Submit edge cases
// ---------------------------------------------------------------------------

func TestService_Submit_alreadyRunning(t *testing.T) {
	// When the agent is stuck running with no cancel func, submit should
	// wait up to 5 seconds then force-start a new turn.
	svc := &Service{
		apiKey:        "fake",
		modelID:       "fake",
		running:       true,
		disabledTools: map[string]bool{},
	}

	var events []Event
	var mu sync.Mutex
	svc.Submit("Hello", func(evt Event) {
		mu.Lock()
		events = append(events, evt)
		mu.Unlock()
	})

	mu.Lock()
	defer mu.Unlock()

	// The old running=true with no cancelFunc gets force-cleared after 5s,
	// then the real submit proceeds and fails because there's no provider.
	if len(events) != 1 {
		t.Fatalf("expected 1 event, got %d", len(events))
	}
	if events[0].Kind != EventError {
		t.Errorf("expected EventError, got %d", events[0].Kind)
	}
}

func TestService_Submit_cancelledBeforeLoop(t *testing.T) {
	st := newMockStore()
	sess := &domain.Session{ID: "sess-cancel", Title: "test"}
	st.addSession(sess)

	svc := NewService("key", "model", "label", st, sess, &errorProvider{})
	svc.Cwd = "/tmp"

	var events []Event
	svc.Submit("Hello", func(evt Event) {
		events = append(events, evt)
	})

	// The error provider causes a non-retryable error, so
	// no stream/turn events should be emitted.
	for _, evt := range events {
		if evt.Kind == EventStreamDone || evt.Kind == EventTurnDone {
			t.Errorf("unexpected event kind %d after error provider", evt.Kind)
		}
	}
}

func TestService_Submit_allowedTools(t *testing.T) {
	store := newMockStore()
	sess := &domain.Session{ID: domain.NewUUID(), Title: "test", Model: "fake"}
	store.addSession(sess)

	prov := &toolCapturingProvider{}
	svc := NewService("key", "fake", "fake", store, sess, prov)
	svc.Cwd = "."

	// Restrict to only 2 tools
	svc.SetAllowedTools([]string{"file_read", "grep"})

	var events []Event
	var mu sync.Mutex
	svc.Submit("read this file", func(evt Event) {
		mu.Lock()
		events = append(events, evt)
		mu.Unlock()
	})

	mu.Lock()
	defer mu.Unlock()

	// Should complete without error
	var hasError bool
	for _, evt := range events {
		if evt.Kind == EventError {
			hasError = true
			t.Logf("error event: %v", evt.Err)
		}
	}
	if hasError {
		t.Error("expected no errors")
	}

	// Verify the provider only received allowed tools
	if len(prov.capturedTools) == 0 {
		t.Fatal("provider was not called")
	}
	for _, spec := range prov.capturedTools {
		if spec.Name != "file_read" && spec.Name != "grep" {
			t.Errorf("tool %q should have been filtered out", spec.Name)
		}
	}
	// Should have exactly 2 tools
	if len(prov.capturedTools) != 2 {
		t.Errorf("expected 2 tools, got %d: %v", len(prov.capturedTools), toolNames(prov.capturedTools))
	}
}

func TestService_Submit_noAllowedTools(t *testing.T) {
	store := newMockStore()
	sess := &domain.Session{ID: domain.NewUUID(), Title: "test", Model: "fake"}
	store.addSession(sess)

	prov := &toolCapturingProvider{}
	svc := NewService("key", "fake", "fake", store, sess, prov)
	svc.Cwd = "."

	// No allowlist set — should get all tools
	var events []Event
	var mu sync.Mutex
	svc.Submit("do something", func(evt Event) {
		mu.Lock()
		events = append(events, evt)
		mu.Unlock()
	})

	mu.Lock()
	defer mu.Unlock()

	// Should have many tools (all built-in tools)
	if len(prov.capturedTools) < 10 {
		t.Errorf("expected many tools without allowlist, got %d", len(prov.capturedTools))
	}
}

func toolNames(specs []provider.ToolSpec) []string {
	names := make([]string, len(specs))
	for i, s := range specs {
		names[i] = s.Name
	}
	return names
}
