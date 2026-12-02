// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"testing"
	"time"
)

func TestLoadNodes_KeepsLastContact(t *testing.T) {
	contact := time.Now().UTC().Add(-20 * time.Minute).Truncate(time.Second)
	tests := []struct {
		name, stored string
		want         time.Time
	}{
		{"registry time", contact.Format(time.RFC3339), contact},
		{"sqlite default time", contact.Format(time.DateTime), contact},
		{"unreadable time is unknown, not the restart time", "garbage", time.Time{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := newTestHub(t)
			node, err := h.registerNode("w", "127.0.0.1", 4001, "tok", "test", NodeCapabilities{InstanceID: "i-1"})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := h.db.Exec(`UPDATE nodes SET last_seen_at = ? WHERE id = ?`, tc.stored, node.ID); err != nil {
				t.Fatal(err)
			}
			// A Hub restart: a new registry over the same database.
			reloaded := &Hub{db: h.db, nodes: make(map[string]*Node)}
			reloaded.loadNodes()
			got := reloaded.getNode(node.ID)
			if got == nil {
				if tc.want.IsZero() {
					return // purged as long offline, which is also not "just now"
				}
				t.Fatal("node lost on restart")
			}
			if got.Status != StatusOffline || !got.LastSeenAt.Equal(tc.want) {
				t.Fatalf("after restart: status %s, last seen %v; want offline, %v", got.Status, got.LastSeenAt, tc.want)
			}
		})
	}
}

func TestNodeLastSeen(t *testing.T) {
	at := time.Date(2026, 11, 30, 9, 15, 0, 0, time.UTC)
	tests := []struct {
		name string
		at   time.Time
		want string
	}{
		{"known contact", at, "2026-11-30T09:15:00Z"},
		{"local time is shown in UTC", at.In(time.FixedZone("x", 3600)), "2026-11-30T09:15:00Z"},
		{"no contact on record", time.Time{}, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := nodeLastSeen(tc.at); got != tc.want {
				t.Fatalf("nodeLastSeen = %q, want %q", got, tc.want)
			}
		})
	}
}
