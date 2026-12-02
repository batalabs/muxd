// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import "testing"

func TestNodeIdentitySurvivesDuplicateNamesAndReload(t *testing.T) {
	h := newTestHub(t)
	a, err := h.registerNode("shared", "127.0.0.1", 4001, "node-a", "test", NodeCapabilities{
		InstanceID: "instance-a", Engines: []string{"native"},
	})
	if err != nil {
		t.Fatal(err)
	}
	b, err := h.registerNode("shared", "127.0.0.1", 4002, "node-b", "test", NodeCapabilities{
		InstanceID: "instance-b", Engines: []string{"native"},
	})
	if err != nil || a.ID == b.ID {
		t.Fatalf("instances with matching display names collided: %v", err)
	}
	reloaded := &Hub{db: h.db, nodes: make(map[string]*Node)}
	reloaded.loadNodes()
	if loaded := reloaded.getNode(a.ID); loaded == nil || loaded.Status != StatusOffline || loaded.InstanceID != "instance-a" || len(loaded.Engines) != 1 {
		t.Fatal("identity, engines, or offline status lost on Hub restart")
	}
	again, err := reloaded.registerNode("shared", "127.0.0.1", 4020, "node-a", "test", NodeCapabilities{InstanceID: "instance-a"})
	if err != nil || again.ID != a.ID || again.Status != StatusOnline || again.Port != 4020 {
		t.Fatalf("registration did not restore the original identity: %v", err)
	}
}
