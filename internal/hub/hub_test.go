// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func testDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	if err := migrateHub(db); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func TestMigrateHub_MemoryTable(t *testing.T) {
	db := testDB(t)

	// Insert
	_, err := db.Exec(`INSERT INTO memory (key, value) VALUES ('test_key', 'test_value')`)
	if err != nil {
		t.Fatalf("insert into memory: %v", err)
	}

	// Read back
	var val string
	err = db.QueryRow(`SELECT value FROM memory WHERE key = ?`, "test_key").Scan(&val)
	if err != nil {
		t.Fatalf("select from memory: %v", err)
	}
	if val != "test_value" {
		t.Errorf("expected test_value, got %s", val)
	}

	// Upsert
	_, err = db.Exec(`INSERT INTO memory (key, value, updated_at) VALUES ('test_key', 'updated', datetime('now'))
		ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`)
	if err != nil {
		t.Fatalf("upsert: %v", err)
	}
	err = db.QueryRow(`SELECT value FROM memory WHERE key = ?`, "test_key").Scan(&val)
	if err != nil {
		t.Fatalf("select after upsert: %v", err)
	}
	if val != "updated" {
		t.Errorf("expected updated, got %s", val)
	}
}

func newTestHub(t *testing.T) *Hub {
	t.Helper()
	db := testDB(t)
	return &Hub{
		db:        db,
		token:     "test-token",
		local:     true,
		nodes:     make(map[string]*Node),
		logBroker: newLogBroker(),
		ready:     make(chan struct{}),
		done:      make(chan struct{}),
	}
}

func TestHub_MemoryGetPut(t *testing.T) {
	h := newTestHub(t)

	// PUT memory
	body, _ := json.Marshal(map[string]any{
		"facts": map[string]string{"stack": "Go", "db": "SQLite"},
	})
	req := httptest.NewRequest("PUT", "/api/hub/memory", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.handlePutMemory(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("PUT memory: expected 200, got %d: %s", w.Code, w.Body.String())
	}

	// GET memory
	req = httptest.NewRequest("GET", "/api/hub/memory", nil)
	w = httptest.NewRecorder()
	h.handleGetMemory(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("GET memory: expected 200, got %d", w.Code)
	}

	var result map[string]string
	json.NewDecoder(w.Body).Decode(&result)
	if result["stack"] != "Go" || result["db"] != "SQLite" {
		t.Errorf("unexpected memory: %v", result)
	}

	// PUT with empty value to delete
	body, _ = json.Marshal(map[string]any{
		"facts": map[string]string{"db": ""},
	})
	req = httptest.NewRequest("PUT", "/api/hub/memory", bytes.NewReader(body))
	w = httptest.NewRecorder()
	h.handlePutMemory(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("PUT delete: expected 200, got %d", w.Code)
	}

	// Verify deletion
	req = httptest.NewRequest("GET", "/api/hub/memory", nil)
	w = httptest.NewRecorder()
	h.handleGetMemory(w, req)
	result = make(map[string]string)
	json.NewDecoder(w.Body).Decode(&result)
	if _, ok := result["db"]; ok {
		t.Error("expected db key to be deleted")
	}
	if result["stack"] != "Go" {
		t.Error("expected stack to remain")
	}
}

func TestHub_MemoryPut_emptyFacts(t *testing.T) {
	h := newTestHub(t)

	body, _ := json.Marshal(map[string]any{"facts": map[string]string{}})
	req := httptest.NewRequest("PUT", "/api/hub/memory", bytes.NewReader(body))
	w := httptest.NewRecorder()
	h.handlePutMemory(w, req)
	if w.Code != http.StatusBadRequest {
		t.Errorf("expected 400 for empty facts, got %d", w.Code)
	}
}

// ---------------------------------------------------------------------------
// Node Registration & Lifecycle
// ---------------------------------------------------------------------------

func TestHub_RegisterNode(t *testing.T) {
	h := newTestHub(t)

	node, err := h.registerNode("node-a", "127.0.0.1", 9000, "tok-a", "0.1.0", NodeCapabilities{})
	if err != nil {
		t.Fatalf("registerNode: %v", err)
	}
	if node.ID == "" {
		t.Fatal("expected non-empty node ID")
	}
	if node.Name != "node-a" {
		t.Errorf("expected name node-a, got %s", node.Name)
	}
	if node.Status != StatusOnline {
		t.Errorf("expected status online, got %s", node.Status)
	}

	nodes := h.listNodes()
	if len(nodes) != 1 {
		t.Fatalf("expected 1 node, got %d", len(nodes))
	}
	if nodes[0].ID != node.ID {
		t.Errorf("listed node ID mismatch: got %s, want %s", nodes[0].ID, node.ID)
	}
}

func TestHub_RegisterNode_reregister(t *testing.T) {
	h := newTestHub(t)

	node1, err := h.registerNode("same-name", "127.0.0.1", 9000, "tok-1", "0.1.0", NodeCapabilities{})
	if err != nil {
		t.Fatalf("first register: %v", err)
	}

	node2, err := h.registerNode("same-name", "127.0.0.1", 9001, "tok-2", "0.2.0", NodeCapabilities{})
	if err != nil {
		t.Fatalf("second register: %v", err)
	}

	// Should reuse the same ID, not create a duplicate.
	if node2.ID != node1.ID {
		t.Errorf("expected same ID on re-register, got %s and %s", node1.ID, node2.ID)
	}

	nodes := h.listNodes()
	if len(nodes) != 1 {
		t.Fatalf("expected 1 node after re-register, got %d", len(nodes))
	}

	// Verify updated fields.
	n := h.getNode(node1.ID)
	if n.Port != 9001 {
		t.Errorf("expected port 9001 after re-register, got %d", n.Port)
	}
	if n.Version != "0.2.0" {
		t.Errorf("expected version 0.2.0 after re-register, got %s", n.Version)
	}
}

func TestHub_DeregisterNode(t *testing.T) {
	h := newTestHub(t)

	node, err := h.registerNode("node-b", "127.0.0.1", 9000, "tok-b", "0.1.0", NodeCapabilities{})
	if err != nil {
		t.Fatalf("registerNode: %v", err)
	}

	if err := h.deregisterNode(node.ID); err != nil {
		t.Fatalf("deregisterNode: %v", err)
	}

	if got := h.getNode(node.ID); got != nil {
		t.Error("expected node to be gone after deregister")
	}

	nodes := h.listNodes()
	if len(nodes) != 0 {
		t.Errorf("expected 0 nodes after deregister, got %d", len(nodes))
	}
}

func TestHub_DeregisterNode_notFound(t *testing.T) {
	h := newTestHub(t)

	// deregisterNode on a non-existent ID should not return an error
	// (the DELETE SQL succeeds even if no rows match).
	err := h.deregisterNode("non-existent-id")
	if err != nil {
		t.Errorf("expected no error for deregistering non-existent node, got: %v", err)
	}
}

func TestHub_TouchNode(t *testing.T) {
	h := newTestHub(t)

	node, err := h.registerNode("node-c", "127.0.0.1", 9000, "tok-c", "0.1.0", NodeCapabilities{})
	if err != nil {
		t.Fatalf("registerNode: %v", err)
	}

	originalLastSeen := node.LastSeenAt

	// Small sleep to ensure time difference.
	// We can't avoid this since touchNode uses time.Now().
	if err := h.touchNode(node.ID, NodeCapabilities{}); err != nil {
		t.Fatalf("touchNode: %v", err)
	}

	updated := h.getNode(node.ID)
	if updated == nil {
		t.Fatal("node not found after touch")
	}
	if !updated.LastSeenAt.After(originalLastSeen) && !updated.LastSeenAt.Equal(originalLastSeen) {
		t.Errorf("expected LastSeenAt to be >= original, got %v <= %v", updated.LastSeenAt, originalLastSeen)
	}
	if updated.Status != StatusOnline {
		t.Errorf("expected status online after touch, got %s", updated.Status)
	}
}

// ---------------------------------------------------------------------------
// Auth Middleware
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// Health Endpoint
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// Node List/Get Endpoints (via mux for PathValue support)
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// Log Ingestion
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// Proxy Handler
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// SweepOfflineNodes
// ---------------------------------------------------------------------------

func TestHub_SweepOfflineNodes(t *testing.T) {
	h := newTestHub(t)

	node, err := h.registerNode("stale-node", "127.0.0.1", 9000, "tok-s", "0.1.0", NodeCapabilities{})
	if err != nil {
		t.Fatalf("register: %v", err)
	}

	// Manually backdate LastSeenAt to exceed the 90s offline cutoff.
	oldTime := time.Now().UTC().Add(-2 * time.Minute)
	h.mu.Lock()
	h.nodes[node.ID].LastSeenAt = oldTime
	h.mu.Unlock()

	h.sweepOfflineNodes()

	n := h.getNode(node.ID)
	if n == nil {
		t.Fatal("node should still exist after sweep (just marked offline)")
	}
	if n.Status != StatusOffline {
		t.Errorf("expected node status offline after sweep, got %s", n.Status)
	}
}

func TestHub_MemoryPut_storageError(t *testing.T) {
	h := newTestHub(t)
	if _, err := h.db.Exec(`DROP TABLE memory`); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name  string
		facts map[string]string
	}{
		{name: "upsert failure is reported", facts: map[string]string{"stack": "Go"}},
		{name: "delete failure is reported", facts: map[string]string{"stack": ""}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			body, _ := json.Marshal(map[string]any{"facts": tc.facts})
			req := httptest.NewRequest("PUT", "/api/hub/memory", bytes.NewReader(body))
			w := httptest.NewRecorder()
			h.handlePutMemory(w, req)
			if w.Code != http.StatusInternalServerError {
				t.Errorf("expected 500 when the memory table is unavailable, got %d: %s", w.Code, w.Body.String())
			}
		})
	}
}

func TestHub_LocalCredentialAPIIsLocalOnly(t *testing.T) {
	t.Run("rejects the credential unless the Hub runs in local mode", func(t *testing.T) {
		h := newTestHub(t)
		h.local = false
		mux := http.NewServeMux()
		h.registerRoutes(mux)
		req := httptest.NewRequest(http.MethodGet, "/api/hub/nodes", nil)
		req.Header.Set("Authorization", "Bearer "+h.token)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("GET /api/hub/nodes = %d, want 401", w.Code)
		}
	})
	for _, tc := range []struct {
		name  string
		setup func(*Hub)
	}{
		{"refuses to start a Hub without sign-in outside local mode", func(h *Hub) {}},
		{"refuses to start a local Hub on a public address", func(h *Hub) { h.SetLocalMode(); h.SetBindAddress("0.0.0.0") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := NewHub(testDB(t), nil, nil, "")
			tc.setup(h)
			if err := h.Start(0); err == nil || !strings.Contains(err.Error(), "built-in local Hub") {
				t.Fatalf("Start() error = %v, want the local-only refusal", err)
			}
		})
	}
}

func TestHub_registerNode_reportsStoreFailureOnReRegister(t *testing.T) {
	h := newTestHub(t)
	if _, err := h.registerNode("node-a", "127.0.0.1", 9000, "tok-a", "0.1.0", NodeCapabilities{}); err != nil {
		t.Fatalf("registerNode: %v", err)
	}
	if err := h.db.Close(); err != nil {
		t.Fatalf("closing db: %v", err)
	}
	if _, err := h.registerNode("node-a", "127.0.0.1", 9001, "tok-a", "0.2.0", NodeCapabilities{}); err == nil {
		t.Fatal("re-registering with an unusable store reported success")
	}
}

func TestNewHubServer_boundsHeaderReads(t *testing.T) {
	if got := newHubServer(http.NotFoundHandler()).ReadHeaderTimeout; got <= 0 {
		t.Fatalf("ReadHeaderTimeout = %v, want a positive limit against slow-header clients", got)
	}
}
