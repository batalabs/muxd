// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/provider"
)

// ---------------------------------------------------------------------------
// Mock store for tests
// ---------------------------------------------------------------------------

type mockStore struct {
	mu       sync.Mutex
	messages map[string][]domain.TranscriptMessage
	sessions map[string]*domain.Session
}

func newMockStore() *mockStore {
	return &mockStore{
		messages: make(map[string][]domain.TranscriptMessage),
		sessions: make(map[string]*domain.Session),
	}
}

func (s *mockStore) AppendMessage(sessionID, role, content string, tokens int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.messages[sessionID] = append(s.messages[sessionID], domain.TranscriptMessage{
		Role:    role,
		Content: content,
	})
	return nil
}

func (s *mockStore) AppendMessageBlocks(sessionID, role string, blocks []domain.ContentBlock, tokens int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	msg := domain.TranscriptMessage{Role: role, Blocks: blocks}
	msg.Content = msg.TextContent()
	s.messages[sessionID] = append(s.messages[sessionID], msg)
	return nil
}

func (s *mockStore) UpdateSessionTokens(sessionID string, inputTokens, outputTokens int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sess, ok := s.sessions[sessionID]; ok {
		sess.InputTokens = inputTokens
		sess.OutputTokens = outputTokens
		sess.TotalTokens = inputTokens + outputTokens
	}
	return nil
}

func (s *mockStore) UpdateSessionTitle(sessionID, title string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sess, ok := s.sessions[sessionID]; ok {
		sess.Title = title
	}
	return nil
}

func (s *mockStore) UpdateSessionModel(sessionID, model string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sess, ok := s.sessions[sessionID]; ok {
		sess.Model = model
	}
	return nil
}

func (s *mockStore) GetMessages(sessionID string) ([]domain.TranscriptMessage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	msgs := s.messages[sessionID]
	out := make([]domain.TranscriptMessage, len(msgs))
	copy(out, msgs)
	return out, nil
}

func (s *mockStore) CreateSession(projectPath, model string) (*domain.Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess := &domain.Session{
		ID:          domain.NewUUID(),
		ProjectPath: projectPath,
		Title:       "New Session",
		Model:       model,
	}
	s.sessions[sess.ID] = sess
	return sess, nil
}

func (s *mockStore) UpdateSessionTags(sessionID, tags string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sess, ok := s.sessions[sessionID]; ok {
		sess.Tags = tags
	}
	return nil
}

func (s *mockStore) SaveCompaction(sessionID, summaryText, summaryFormat string, cutoffSequence int) error {
	return nil
}

func (s *mockStore) LatestCompaction(sessionID string) (string, string, int, error) {
	return "", "text", 0, fmt.Errorf("no compaction")
}

func (s *mockStore) GetMessagesAfterSequence(sessionID string, afterSequence int) ([]domain.TranscriptMessage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.messages[sessionID], nil
}

func (s *mockStore) MessageMaxSequence(sessionID string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.messages[sessionID]), nil
}

func (s *mockStore) BranchSession(fromSessionID string, atSequence int) (*domain.Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	src, ok := s.sessions[fromSessionID]
	if !ok {
		return nil, fmt.Errorf("session not found")
	}
	newSess := &domain.Session{
		ID:              domain.NewUUID(),
		ProjectPath:     src.ProjectPath,
		Title:           src.Title + " (branch)",
		Model:           src.Model,
		ParentSessionID: fromSessionID,
		BranchPoint:     atSequence,
	}
	s.sessions[newSess.ID] = newSess
	return newSess, nil
}

func (s *mockStore) addSession(sess *domain.Session) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sessions[sess.ID] = sess
}

// ---------------------------------------------------------------------------
// testAnthropicProvider -routes through StreamMessagePure (respects TestAPIURL)
// ---------------------------------------------------------------------------

// testAnthropicProvider implements provider.Provider and delegates to
// provider.StreamMessagePure, which respects provider.TestAPIURL.
// Use this for tests that set TestAPIURL to a local httptest.Server.
type testAnthropicProvider struct{}

func (p *testAnthropicProvider) Name() string { return "anthropic" }
func (p *testAnthropicProvider) StreamMessage(ctx context.Context, apiKey, modelID string, msgs []domain.TranscriptMessage, tools []provider.ToolSpec, system string, callbacks provider.StreamCallbacks) ([]domain.ContentBlock, string, provider.Usage, error) {
	return provider.StreamMessagePure(ctx, apiKey, modelID, msgs, tools, system, callbacks)
}
func (p *testAnthropicProvider) FetchModels(apiKey string) ([]domain.APIModelInfo, error) {
	return nil, nil
}

// ---------------------------------------------------------------------------
// SSE event type for fake server
// ---------------------------------------------------------------------------

type sseMessage struct {
	Type    string `json:"type"`
	Message *struct {
		Usage struct {
			InputTokens  int `json:"input_tokens"`
			OutputTokens int `json:"output_tokens"`
		} `json:"usage"`
	} `json:"message,omitempty"`
}

// fakeSSEServer creates an httptest.Server that returns a canned SSE response
// simulating an Anthropic messages stream.
func fakeSSEServer(t *testing.T, blocks []domain.ContentBlock, stopReason string, inputTokens, outputTokens int) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)

		// message_start
		msgStart := sseMessage{Type: "message_start"}
		msgStart.Message = &struct {
			Usage struct {
				InputTokens  int `json:"input_tokens"`
				OutputTokens int `json:"output_tokens"`
			} `json:"usage"`
		}{}
		msgStart.Message.Usage.InputTokens = inputTokens
		data, _ := json.Marshal(msgStart)
		fmt.Fprintf(w, "data: %s\n\n", data)

		for i, b := range blocks {
			// content_block_start
			startEvt := map[string]any{
				"type":  "content_block_start",
				"index": i,
				"content_block": map[string]any{
					"type": b.Type,
					"id":   b.ToolUseID,
					"name": b.ToolName,
				},
			}
			data, _ = json.Marshal(startEvt)
			fmt.Fprintf(w, "data: %s\n\n", data)

			// content_block_delta
			switch b.Type {
			case "text":
				deltaEvt := map[string]any{
					"type":  "content_block_delta",
					"index": i,
					"delta": map[string]any{
						"type": "text_delta",
						"text": b.Text,
					},
				}
				data, _ = json.Marshal(deltaEvt)
				fmt.Fprintf(w, "data: %s\n\n", data)
			case "tool_use":
				inputJSON, _ := json.Marshal(b.ToolInput)
				deltaEvt := map[string]any{
					"type":  "content_block_delta",
					"index": i,
					"delta": map[string]any{
						"type":         "input_json_delta",
						"partial_json": string(inputJSON),
					},
				}
				data, _ = json.Marshal(deltaEvt)
				fmt.Fprintf(w, "data: %s\n\n", data)
			}

			// content_block_stop
			stopEvt := map[string]any{
				"type":  "content_block_stop",
				"index": i,
			}
			data, _ = json.Marshal(stopEvt)
			fmt.Fprintf(w, "data: %s\n\n", data)
		}

		// message_delta
		msgDelta := map[string]any{
			"type": "message_delta",
			"usage": map[string]any{
				"output_tokens": outputTokens,
			},
			"delta": map[string]any{
				"stop_reason": stopReason,
			},
		}
		data, _ = json.Marshal(msgDelta)
		fmt.Fprintf(w, "data: %s\n\n", data)
	}))
}

// funcProvider is a provider whose StreamMessage behavior is supplied by the
// test, for driving the agent loop through specific provider responses.
type funcProvider struct {
	stream func(ctx context.Context, msgs []domain.TranscriptMessage) ([]domain.ContentBlock, string, provider.Usage, error)
}

func (p *funcProvider) Name() string { return "func" }

func (p *funcProvider) FetchModels(string) ([]domain.APIModelInfo, error) { return nil, nil }

func (p *funcProvider) StreamMessage(ctx context.Context, _, _ string, msgs []domain.TranscriptMessage, _ []provider.ToolSpec, _ string, _ provider.StreamCallbacks) ([]domain.ContentBlock, string, provider.Usage, error) {
	return p.stream(ctx, msgs)
}

// runWithTimeout runs fn in a goroutine and fails the test if it has not
// returned within d. A hung fn is left running; the test binary exits anyway.
func runWithTimeout(t *testing.T, d time.Duration, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn()
	}()
	select {
	case <-done:
	case <-time.After(d):
		t.Fatalf("did not return within %s", d)
	}
}
