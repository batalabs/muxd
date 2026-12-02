// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	_ "modernc.org/sqlite"
)

func TestNodeClient_PushMemory(t *testing.T) {
	var received map[string]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/hub/memory" || r.Method != "PUT" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		var req struct {
			Facts map[string]string `json:"facts"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		received = req.Facts
		json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
	}))
	defer srv.Close()

	c := NewNodeClient(srv.URL, "hub-tok", "node-tok")
	err := c.PushMemory(map[string]string{"new_key": "new_value"})
	if err != nil {
		t.Fatal(err)
	}
	if received["new_key"] != "new_value" {
		t.Errorf("unexpected pushed facts: %v", received)
	}
}

func TestNodeClient_Heartbeat_404_returnsNodePurged(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeHubJSON(w, http.StatusNotFound, map[string]string{"error": "node not found"})
	}))
	defer srv.Close()

	c := NewNodeClient(srv.URL, "hub-tok", "node-tok")
	err := c.Heartbeat("some-node-id")
	if err == nil {
		t.Fatal("expected error for 404 heartbeat")
	}
	if !IsNodePurgedError(err) {
		t.Errorf("expected node purged error, got: %v", err)
	}
}

func TestNodeClient_Heartbeat_500_notPurgedError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeHubJSON(w, http.StatusInternalServerError, map[string]string{"error": "db busy"})
	}))
	defer srv.Close()

	c := NewNodeClient(srv.URL, "hub-tok", "node-tok")
	err := c.Heartbeat("some-node-id")
	if err == nil {
		t.Fatal("expected error for 500 heartbeat")
	}
	if IsNodePurgedError(err) {
		t.Error("500 error should not be a node-purged error")
	}
}
