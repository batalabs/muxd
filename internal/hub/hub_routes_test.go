// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

func TestHub_WithAuth_validToken(t *testing.T) {
	h := newTestHub(t)

	called := false
	handler := h.withAuth(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusOK)
	})

	req := httptest.NewRequest("GET", "/test", nil)
	req.Header.Set("Authorization", "Bearer test-token")
	w := httptest.NewRecorder()
	handler(w, req)

	if !called {
		t.Error("expected handler to be called with valid token")
	}
	if w.Code != http.StatusOK {
		t.Errorf("expected 200, got %d", w.Code)
	}
}

func TestHub_WithAuth_missingToken(t *testing.T) {
	h := newTestHub(t)

	called := false
	handler := h.withAuth(func(w http.ResponseWriter, r *http.Request) {
		called = true
	})

	req := httptest.NewRequest("GET", "/test", nil)
	// No Authorization header
	w := httptest.NewRecorder()
	handler(w, req)

	if called {
		t.Error("handler should not be called without auth header")
	}
	if w.Code != http.StatusUnauthorized {
		t.Errorf("expected 401, got %d", w.Code)
	}
}

func TestHub_WithAuth_wrongToken(t *testing.T) {
	h := newTestHub(t)

	called := false
	handler := h.withAuth(func(w http.ResponseWriter, r *http.Request) {
		called = true
	})

	req := httptest.NewRequest("GET", "/test", nil)
	req.Header.Set("Authorization", "Bearer wrong-token")
	w := httptest.NewRecorder()
	handler(w, req)

	if called {
		t.Error("handler should not be called with wrong token")
	}
	if w.Code != http.StatusUnauthorized {
		t.Errorf("expected 401, got %d", w.Code)
	}
}

func TestHub_WithAuth_emptyBearerPrefix(t *testing.T) {
	h := newTestHub(t)

	called := false
	handler := h.withAuth(func(w http.ResponseWriter, r *http.Request) {
		called = true
	})

	req := httptest.NewRequest("GET", "/test", nil)
	req.Header.Set("Authorization", "Bearer ")
	w := httptest.NewRecorder()
	handler(w, req)

	if called {
		t.Error("handler should not be called with empty bearer token")
	}
	if w.Code != http.StatusUnauthorized {
		t.Errorf("expected 401, got %d", w.Code)
	}
}

func TestHub_HandleHealth(t *testing.T) {
	h := newTestHub(t)

	req := httptest.NewRequest("GET", "/api/health", nil)
	w := httptest.NewRecorder()
	h.handleHealth(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}

	var resp map[string]any
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}

	for _, key := range []string{"status", "mode", "pid", "port"} {
		if _, ok := resp[key]; !ok {
			t.Errorf("expected key %q in health response", key)
		}
	}
	if resp["status"] != "ok" {
		t.Errorf("expected status ok, got %v", resp["status"])
	}
	if resp["mode"] != "hub" {
		t.Errorf("expected mode hub, got %v", resp["mode"])
	}
}

func newTestMux(h *Hub) *http.ServeMux {
	mux := http.NewServeMux()
	h.registerRoutes(mux)
	return mux
}

func TestHub_HandleListNodes(t *testing.T) {
	h := newTestHub(t)

	// Register two nodes.
	n1, err := h.registerNode("alpha", "127.0.0.1", 8001, "tok-a", "0.1.0", NodeCapabilities{})
	if err != nil {
		t.Fatalf("register node 1: %v", err)
	}
	n2, err := h.registerNode("beta", "127.0.0.1", 8002, "tok-b", "0.1.0", NodeCapabilities{})
	if err != nil {
		t.Fatalf("register node 2: %v", err)
	}

	mux := newTestMux(h)
	req := httptest.NewRequest("GET", "/api/hub/nodes", nil)
	req.Header.Set("Authorization", "Bearer test-token")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var nodes []Node
	if err := json.NewDecoder(w.Body).Decode(&nodes); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(nodes) != 2 {
		t.Fatalf("expected 2 nodes, got %d", len(nodes))
	}

	ids := map[string]bool{n1.ID: false, n2.ID: false}
	for _, n := range nodes {
		ids[n.ID] = true
	}
	for id, found := range ids {
		if !found {
			t.Errorf("node %s not found in list response", id)
		}
	}
}

func TestHub_HandleGetNode(t *testing.T) {
	h := newTestHub(t)

	node, err := h.registerNode("gamma", "127.0.0.1", 8003, "tok-g", "0.1.0", NodeCapabilities{})
	if err != nil {
		t.Fatalf("register: %v", err)
	}

	mux := newTestMux(h)
	req := httptest.NewRequest("GET", "/api/hub/nodes/"+node.ID, nil)
	req.Header.Set("Authorization", "Bearer test-token")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var got Node
	if err := json.NewDecoder(w.Body).Decode(&got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got.ID != node.ID {
		t.Errorf("expected ID %s, got %s", node.ID, got.ID)
	}
	if got.Name != "gamma" {
		t.Errorf("expected name gamma, got %s", got.Name)
	}
}

func TestHub_HandleGetNode_notFound(t *testing.T) {
	h := newTestHub(t)

	mux := newTestMux(h)
	req := httptest.NewRequest("GET", "/api/hub/nodes/nonexistent-id", nil)
	req.Header.Set("Authorization", "Bearer test-token")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if w.Code != http.StatusNotFound {
		t.Errorf("expected 404, got %d: %s", w.Code, w.Body.String())
	}
}

func TestHub_HandleIngestLog(t *testing.T) {
	h := newTestHub(t)

	body, _ := json.Marshal(ingestLogRequest{
		Level:   "info",
		Message: "hello from node",
		NodeID:  "some-node",
	})

	mux := newTestMux(h)
	req := httptest.NewRequest("POST", "/api/hub/logs", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer test-token")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", w.Code, w.Body.String())
	}

	// Verify it was stored in the database.
	var count int
	if err := h.db.QueryRow(`SELECT COUNT(*) FROM hub_logs WHERE message = ?`, "hello from node").Scan(&count); err != nil {
		t.Fatalf("query hub_logs: %v", err)
	}
	if count != 1 {
		t.Errorf("expected 1 log entry, got %d", count)
	}
}

func TestHub_HandleIngestLog_emptyMessage(t *testing.T) {
	h := newTestHub(t)

	body, _ := json.Marshal(ingestLogRequest{
		Level:   "info",
		Message: "",
		NodeID:  "some-node",
	})

	mux := newTestMux(h)
	req := httptest.NewRequest("POST", "/api/hub/logs", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer test-token")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("expected 400 for empty message, got %d: %s", w.Code, w.Body.String())
	}
}

func TestHub_HandleProxy_nodeNotFound(t *testing.T) {
	h := newTestHub(t)

	mux := newTestMux(h)
	req := httptest.NewRequest("GET", "/api/hub/proxy/nonexistent-node/api/sessions", nil)
	req.Header.Set("Authorization", "Bearer test-token")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if w.Code != http.StatusNotFound {
		t.Errorf("expected 404, got %d: %s", w.Code, w.Body.String())
	}
}

func TestHub_HandleProxy_nodeOffline(t *testing.T) {
	h := newTestHub(t)

	node, err := h.registerNode("offline-node", "127.0.0.1", 9999, "tok-off", "0.1.0", NodeCapabilities{})
	if err != nil {
		t.Fatalf("register: %v", err)
	}

	// Mark the node offline.
	h.mu.Lock()
	h.nodes[node.ID].Status = StatusOffline
	h.mu.Unlock()

	mux := newTestMux(h)
	req := httptest.NewRequest("GET", "/api/hub/proxy/"+node.ID+"/api/sessions", nil)
	req.Header.Set("Authorization", "Bearer test-token")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if w.Code != http.StatusServiceUnavailable {
		t.Errorf("expected 503, got %d: %s", w.Code, w.Body.String())
	}
}

func TestHub_HandleHeartbeat_unknownNode(t *testing.T) {
	h := newTestHub(t)

	mux := newTestMux(h)
	req := httptest.NewRequest("POST", "/api/hub/nodes/nonexistent-id/heartbeat", nil)
	req.Header.Set("Authorization", "Bearer test-token")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if w.Code != http.StatusNotFound {
		t.Errorf("expected 404 for unknown node heartbeat, got %d: %s", w.Code, w.Body.String())
	}
}

func TestHub_LegacyAPI_bodyLimit(t *testing.T) {
	h := newTestHub(t)
	mux := newTestMux(h)
	huge := strings.Repeat("x", 2<<20)

	tests := []struct {
		name   string
		method string
		path   string
		body   any
	}{
		{name: "node registration", method: "POST", path: "/api/hub/nodes/register",
			body: registerRequest{Name: huge, Host: "127.0.0.1", Port: 4096, Token: "tok"}},
		{name: "log ingestion", method: "POST", path: "/api/hub/logs",
			body: ingestLogRequest{Level: "info", Message: huge}},
		{name: "memory update", method: "PUT", path: "/api/hub/memory",
			body: map[string]any{"facts": map[string]string{"k": huge}}},
		{name: "settings update", method: "PUT", path: "/api/hub/settings",
			body: ChannelSettings{SlackBotToken: huge}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			body, err := json.Marshal(tc.body)
			if err != nil {
				t.Fatal(err)
			}
			req := httptest.NewRequest(tc.method, tc.path, bytes.NewReader(body))
			req.Header.Set("Authorization", "Bearer test-token")
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, req)
			if w.Code != http.StatusRequestEntityTooLarge {
				t.Errorf("expected 413 for a %d byte body, got %d", len(body), w.Code)
			}
		})
	}
}
