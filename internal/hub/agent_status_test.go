// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"testing"

	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/store"
)

func agentStatus(t *testing.T, st *store.Store, id string) string {
	t.Helper()
	agent, err := st.GetWorker(id)
	if err != nil {
		t.Fatalf("GetWorker: %v", err)
	}
	return agent.Status
}

func TestAgentBusy_RestoresStatus(t *testing.T) {
	tests := []struct {
		name   string
		before string
		after  string
	}{
		{"an active agent stays active", "active", "active"},
		{"an idle agent stays idle", "idle", "idle"},
		{"an agent in error keeps its error", "error", "error"},
		{"a stale working status left by a crash becomes idle", "working", "idle"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := newTestHub(t)
			st := store.NewStoreWithDB(h.db)
			agent := &domain.Worker{ID: "a1", Name: "agent", Status: tc.before, Channels: "[]", Triggers: "[]",
				ToolScope: "[]", Scope: "{}", ReviewMode: "auto", ChannelConfig: "{}"}
			if err := st.CreateWorker(agent); err != nil {
				t.Fatal(err)
			}
			var busy agentBusy
			end := busy.begin(st, agent.ID, agent.Status)
			if got := agentStatus(t, st, agent.ID); got != "working" {
				t.Errorf("status while handling = %q, want working", got)
			}
			end()
			if got := agentStatus(t, st, agent.ID); got != tc.after {
				t.Errorf("status after handling = %q, want %q", got, tc.after)
			}
		})
	}
}

func TestAgentBusy_OverlappingMessages(t *testing.T) {
	h := newTestHub(t)
	st := store.NewStoreWithDB(h.db)
	agent := &domain.Worker{ID: "a1", Name: "agent", Status: "active", Channels: "[]", Triggers: "[]",
		ToolScope: "[]", Scope: "{}", ReviewMode: "auto", ChannelConfig: "{}"}
	if err := st.CreateWorker(agent); err != nil {
		t.Fatal(err)
	}
	var busy agentBusy
	endFirst := busy.begin(st, agent.ID, "active")
	// The second message reads the row while the first is still running.
	endSecond := busy.begin(st, agent.ID, agentStatus(t, st, agent.ID))
	endFirst()
	if got := agentStatus(t, st, agent.ID); got != "working" {
		t.Errorf("status with one message still running = %q, want working", got)
	}
	endSecond()
	if got := agentStatus(t, st, agent.ID); got != "active" {
		t.Errorf("status after both messages = %q, want active", got)
	}
}
