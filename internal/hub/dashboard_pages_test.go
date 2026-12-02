// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/store"
)

func TestAgentActive(t *testing.T) {
	tests := []struct {
		status string
		want   bool
	}{
		{"active", true},
		{"working", true},
		{"running", true},
		{"idle", false},
		{"error", false},
		{"", false},
	}
	for _, tc := range tests {
		t.Run("status "+tc.status, func(t *testing.T) {
			if got := agentActive(tc.status); got != tc.want {
				t.Errorf("agentActive(%q) = %v, want %v", tc.status, got, tc.want)
			}
		})
	}
}

func TestHandleWebDashboard_AgentsActive(t *testing.T) {
	h := newTestHub(t)
	h.SetStore(store.NewStoreWithDB(h.db))
	for i, status := range []string{"active", "working", "idle", "error"} {
		agent := &domain.Worker{ID: "agent-" + status, Name: "Agent " + string(rune('A'+i)), Status: status,
			Channels: "[]", Triggers: "[]", ToolScope: "[]", Scope: "{}", ReviewMode: "auto", ChannelConfig: "{}"}
		if err := h.store.CreateWorker(agent); err != nil {
			t.Fatalf("create agent: %v", err)
		}
	}
	mux := http.NewServeMux()
	h.registerRoutes(mux)
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(&http.Cookie{Name: "hub_token", Value: h.token})
	req.Header.Set("Accept", "application/json")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("GET / = %d: %s", w.Code, w.Body.String())
	}
	var got reactDashboard
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode dashboard: %v", err)
	}
	if got.Stats.Workers != 4 || got.Stats.WorkersActive != 2 {
		t.Errorf("agents = %d, active = %d; want 4 and 2", got.Stats.Workers, got.Stats.WorkersActive)
	}
}
