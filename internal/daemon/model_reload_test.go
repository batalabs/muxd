// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package daemon

import (
	"strings"
	"testing"

	"github.com/batalabs/muxd/internal/config"
	"github.com/batalabs/muxd/internal/provider"
)

func TestServer_ReloadModel(t *testing.T) {
	t.Cleanup(func() { provider.SetZAICodingPlan(false) })

	t.Run("switches the default model and provider", func(t *testing.T) {
		prefs := config.DefaultPreferences()
		srv := NewServer(nil, "old-key", "old-model", "old-label", nil, &prefs)
		next := config.DefaultPreferences()
		next.Provider, next.Model, next.ZAICodingPlan, next.ZAIAPIKey = "zai", "glm-5.3", true, "new-key"
		if err := srv.ReloadModel(next); err != nil {
			t.Fatal(err)
		}
		if srv.provider == nil || srv.provider.Name() != "zai" {
			t.Fatalf("provider = %v, want zai", srv.provider)
		}
		if srv.modelID != "glm-5.3" || srv.modelLabel != "glm-5.3" || srv.apiKey != "new-key" {
			t.Fatalf("model %q label %q key set %v", srv.modelID, srv.modelLabel, srv.apiKey == "new-key")
		}
		if prefs.Model != "glm-5.3" || !prefs.ZAICodingPlan {
			t.Fatalf("worker preferences not updated: model %q coding plan %v", prefs.Model, prefs.ZAICodingPlan)
		}
	})

	t.Run("rejects an empty model", func(t *testing.T) {
		prefs := config.DefaultPreferences()
		srv := NewServer(nil, "key", "model", "label", nil, &prefs)
		if err := srv.ReloadModel(config.DefaultPreferences()); err == nil {
			t.Fatal("expected an error for an empty model")
		}
	})

	t.Run("requires a key for cloud providers", func(t *testing.T) {
		prefs := config.DefaultPreferences()
		srv := NewServer(nil, "key", "model", "label", nil, &prefs)
		next := config.DefaultPreferences()
		next.Provider, next.Model = "zai", "glm-5.3"
		t.Setenv("ZAI_API_KEY", "")
		err := srv.ReloadModel(next)
		if err == nil || !strings.Contains(err.Error(), "API key") {
			t.Fatalf("got %v, want a missing API key error", err)
		}
		if srv.modelID != "model" {
			t.Fatalf("model changed to %q despite the error", srv.modelID)
		}
	})
}
