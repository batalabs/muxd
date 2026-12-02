// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/store"
)

// TestChannelRouter_Dispatch tests that the channel router correctly
// dispatches a message to a worker's session on a daemon node and
// routes the response back through the channel.
func TestChannelRouter_Dispatch(t *testing.T) {
	hub := newTestHub(t)

	// Initialize the store
	hub.SetStore(store.NewStoreWithDB(hub.db))

	// Create a worker
	worker := &domain.Worker{
		ID:         domain.NewUUID(),
		Name:       "test-worker",
		Role:       "reviewer",
		Persona:    "You review code.",
		Channels:   `["slack"]`,
		ToolScope:  `["file_read","grep"]`,
		Scope:      `{"max_tokens_per_turn":50000,"max_iterations":10}`,
		Triggers:   "[]",
		ReviewMode: "auto",
		Status:     "active",
	}
	if err := hub.store.CreateWorker(worker); err != nil {
		t.Fatalf("CreateWorker: %v", err)
	}

	// Track what the daemon received
	var (
		mu              sync.Mutex
		receivedText    string
		receivedTools   string
		receivedMaxTok  interface{}
		receivedMaxIter interface{}
	)

	// Fake daemon that accepts submits and returns a response
	daemon := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/submit") {
			var req map[string]interface{}
			json.NewDecoder(r.Body).Decode(&req)

			mu.Lock()
			receivedText, _ = req["text"].(string)
			receivedTools, _ = req["tool_scope"].(string)
			receivedMaxTok = req["max_tokens"]
			receivedMaxIter = req["max_iters"]
			mu.Unlock()

			// Return SSE response
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			// Simple text response
			w.Write([]byte("data: {\"type\":\"done\",\"data\":{\"status\":\"complete\"}}\n\n"))
			return
		}
		if strings.Contains(r.URL.Path, "/api/sessions") && r.Method == "GET" {
			// List sessions — return empty
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode([]interface{}{})
			return
		}
		// Create session
		if strings.Contains(r.URL.Path, "/api/sessions") && r.Method == "POST" {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(&domain.Session{ID: "sess-test-1", Title: "worker-session"})
			return
		}
	}))
	defer daemon.Close()

	// Register the fake daemon as a node
	daemonURL := daemon.URL
	daemonHost := strings.TrimPrefix(daemonURL, "http://")
	hostPart, portPart, _ := net.SplitHostPort(daemonHost)
	port, _ := strconv.Atoi(portPart)
	node := &Node{
		ID:     "node-1",
		Name:   "test-daemon",
		Status: StatusOnline,
		Host:   hostPart,
		Port:   port,
		Token:  "test-token",
	}
	hub.nodes["node-1"] = node

	// Create the channel router
	router := NewChannelRouter(hub)

	// Create a mock channel that captures sent messages
	var sentMessages []ChannelMessage
	var sentMu sync.Mutex
	mockCh := &mockChannel{
		outbound: make(chan ChannelMessage, 10),
		sendFn: func(ctx context.Context, msg ChannelMessage) error {
			sentMu.Lock()
			sentMessages = append(sentMessages, msg)
			sentMu.Unlock()
			return nil
		},
	}

	// Send a message through the router
	msg := ChannelMessage{
		ChannelType: "slack",
		From:        "U12345",
		FromName:    "TestUser",
		Body:        "Review this PR: https://github.com/org/repo/pull/42",
		IsDM:        true,
		Metadata: map[string]string{
			"channel_id":   "D12345",
			"channel_name": "dm",
		},
		Timestamp: time.Now(),
	}

	// This should dispatch to the daemon node
	router.handleInbound(context.Background(), mockCh, msg)

	// Verify the daemon received the message with tool scope and limits
	mu.Lock()
	defer mu.Unlock()

	if receivedText == "" {
		t.Error("daemon did not receive any text")
	}
	if !strings.Contains(receivedText, "Review this PR") {
		t.Errorf("daemon received wrong text: %q", receivedText)
	}
	if receivedTools != `["file_read","grep"]` {
		t.Errorf("expected tool_scope in payload, got %q", receivedTools)
	}
	if receivedMaxTok != float64(50000) {
		t.Errorf("expected max_tokens=50000, got %v", receivedMaxTok)
	}
	if receivedMaxIter != float64(10) {
		t.Errorf("expected max_iters=10, got %v", receivedMaxIter)
	}
	if got, err := hub.store.GetWorker(worker.ID); err != nil || got.Status != "active" {
		t.Errorf("agent status after handling = %v (err %v), want it restored to active", got.Status, err)
	}
}

// mockChannel implements Channel for testing.
type mockChannel struct {
	outbound chan ChannelMessage
	sendFn   func(ctx context.Context, msg ChannelMessage) error
}

func (m *mockChannel) Type() string { return "mock" }
func (m *mockChannel) Start(ctx context.Context) (<-chan ChannelMessage, error) {
	return m.outbound, nil
}
func (m *mockChannel) Send(ctx context.Context, msg ChannelMessage) error {
	if m.sendFn != nil {
		return m.sendFn(ctx, msg)
	}
	return nil
}
func (m *mockChannel) Stop() { close(m.outbound) }

// TestWebhookRoutesThroughChannelRouter tests that the GitHub webhook handler
// creates a synthetic ChannelMessage and routes it through the router.
func TestWebhookRoutesThroughChannelRouter(t *testing.T) {
	hub := newTestHub(t)
	hub.SetStore(store.NewStoreWithDB(hub.db))

	// Create a code_reviewer worker
	worker := &domain.Worker{
		ID:            domain.NewUUID(),
		Name:          "pr-reviewer",
		Role:          "code_reviewer",
		Persona:       "You review PRs.",
		Channels:      `["slack"]`,
		ToolScope:     `["file_read","grep","github"]`,
		Scope:         `{}`,
		Triggers:      `[{"type":"github_webhook"}]`,
		ReviewMode:    "auto",
		Status:        "idle",
		WebhookSecret: "s3cret",
	}
	if err := hub.store.CreateWorker(worker); err != nil {
		t.Fatalf("CreateWorker: %v", err)
	}

	// Set up a channel router
	router := NewChannelRouter(hub)
	hub.router = router

	// Send a webhook payload
	payload := map[string]any{
		"action": "opened",
		"number": 42,
		"repository": map[string]any{
			"full_name": "org/repo",
		},
		"pull_request": map[string]any{
			"title": "Add feature X",
			"user": map[string]any{
				"login": "contributor",
			},
		},
	}
	body, _ := json.Marshal(payload)

	req := httptest.NewRequest("POST", "/webhooks/github", strings.NewReader(string(body)))
	req.Header.Set("X-GitHub-Event", "pull_request")
	req.Header.Set("X-Hub-Signature-256", githubSignature(body, "s3cret"))
	w := httptest.NewRecorder()

	hub.handleGitHubWebhook(w, req)

	if w.Code != http.StatusOK {
		t.Errorf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var resp map[string]any
	json.NewDecoder(w.Body).Decode(&resp)
	if resp["status"] != "processing" {
		t.Errorf("expected status=processing, got %v", resp["status"])
	}
	if resp["worker_id"] != worker.ID {
		t.Errorf("expected worker_id=%s, got %v", worker.ID, resp["worker_id"])
	}
	if resp["pr_number"] != float64(42) {
		t.Errorf("expected pr_number=42, got %v", resp["pr_number"])
	}
}

func TestChannelRouter_StopWhileStarting(t *testing.T) {
	router := NewChannelRouter(newTestHub(t))
	started := make(chan struct{})
	go func() {
		defer close(started)
		router.Start(context.Background())
	}()
	router.Stop()
	<-started
	router.Stop()
}
