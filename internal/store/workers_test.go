// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package store

import (
	"testing"

	"github.com/batalabs/muxd/internal/domain"
)

func TestStore_ClearWorkerWebhookSecret(t *testing.T) {
	tests := []struct {
		name   string
		secret string
		id     string
	}{
		{name: "clears a saved secret", secret: "hook-secret", id: "w1"},
		{name: "leaves an empty secret empty", secret: "", id: "w1"},
		{name: "ignores an unknown agent", secret: "hook-secret", id: "missing"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := testStore(t)
			w := &domain.Worker{ID: "w1", Name: "Agent", Role: "agent", Channels: "[]", Triggers: "[]", ToolScope: "[]",
				Scope: "{}", ReviewMode: "auto", Status: "idle", WebhookSecret: tc.secret, ChannelConfig: `{"slack":{"channel":"#dev"}}`}
			if err := s.CreateWorker(w); err != nil {
				t.Fatal(err)
			}
			if err := s.ClearWorkerWebhookSecret(tc.id); err != nil {
				t.Fatalf("ClearWorkerWebhookSecret: %v", err)
			}
			got, err := s.GetWorker("w1")
			if err != nil {
				t.Fatal(err)
			}
			want := tc.secret
			if tc.id == "w1" {
				want = ""
			}
			if got.WebhookSecret != want {
				t.Fatalf("webhook secret = %q, want %q", got.WebhookSecret, want)
			}
			if got.ChannelConfig != w.ChannelConfig || got.Name != w.Name {
				t.Fatalf("other fields changed: %+v", got)
			}
		})
	}
}
