// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConfigDir(t *testing.T) {
	t.Run("returns override when set", func(t *testing.T) {
		orig := configDirOverride
		configDirOverride = "/tmp/test-config"
		t.Cleanup(func() { configDirOverride = orig })

		got := ConfigDir()
		if got != "/tmp/test-config" {
			t.Errorf("expected override dir, got %q", got)
		}
	})

	t.Run("returns home-based path when no override", func(t *testing.T) {
		orig := configDirOverride
		configDirOverride = ""
		t.Cleanup(func() { configDirOverride = orig })

		got := ConfigDir()
		if got == "" {
			t.Fatal("expected non-empty config dir")
		}
		if !strings.HasSuffix(got, filepath.Join(".config", "muxd")) {
			t.Errorf("expected path ending in .config/muxd, got %q", got)
		}
	})
}

func TestDataDir(t *testing.T) {
	dir, err := DataDir()
	if err != nil {
		t.Fatalf("DataDir: %v", err)
	}
	if dir == "" {
		t.Fatal("expected non-empty data dir")
	}
	if !strings.HasSuffix(dir, filepath.Join(".local", "share", "muxd")) {
		t.Errorf("expected path ending in .local/share/muxd, got %q", dir)
	}
	// Directory should exist
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("stat data dir: %v", err)
	}
	if !info.IsDir() {
		t.Error("expected data dir to be a directory")
	}
}

func TestConfigGroupNames(t *testing.T) {
	names := ConfigGroupNames()
	want := []string{"models", "tools", "daemon", "theme", "mobile"}
	if len(names) != len(want) {
		t.Fatalf("expected %d group names, got %d", len(want), len(names))
	}
	for i, n := range names {
		if n != want[i] {
			t.Errorf("group name [%d] = %q, want %q", i, n, want[i])
		}
	}
}

func TestResolveAPIKeySource(t *testing.T) {
	t.Run("returns env when env var set", func(t *testing.T) {
		t.Setenv("ANTHROPIC_API_KEY", "from-env")
		prefs := DefaultPreferences()
		prefs.AnthropicAPIKey = "from-config"

		got := ResolveAPIKeySource(prefs, "anthropic")
		if got != "env" {
			t.Errorf("expected 'env', got %q", got)
		}
	})

	t.Run("returns config when only config set", func(t *testing.T) {
		t.Setenv("OPENAI_API_KEY", "")
		prefs := DefaultPreferences()
		prefs.OpenAIAPIKey = "from-config"

		got := ResolveAPIKeySource(prefs, "openai")
		if got != "config" {
			t.Errorf("expected 'config', got %q", got)
		}
	})

	t.Run("returns empty when neither set", func(t *testing.T) {
		t.Setenv("GOOGLE_API_KEY", "")
		prefs := DefaultPreferences()

		got := ResolveAPIKeySource(prefs, "google")
		if got != "" {
			t.Errorf("expected empty, got %q", got)
		}
	})

	t.Run("fireworks from config", func(t *testing.T) {
		t.Setenv("FIREWORKS_API_KEY", "")
		prefs := DefaultPreferences()
		prefs.FireworksAPIKey = "fw-key"

		got := ResolveAPIKeySource(prefs, "fireworks")
		if got != "config" {
			t.Errorf("expected 'config', got %q", got)
		}
	})

	t.Run("unknown provider returns empty", func(t *testing.T) {
		prefs := DefaultPreferences()
		got := ResolveAPIKeySource(prefs, "unknown-provider")
		if got != "" {
			t.Errorf("expected empty for unknown provider, got %q", got)
		}
	})
}

func TestLoadProviderAPIKey_googleFromPrefs(t *testing.T) {
	prefs := DefaultPreferences()
	prefs.GoogleAPIKey = "google-from-prefs"
	t.Setenv("GOOGLE_API_KEY", "")

	key, err := LoadProviderAPIKey(prefs, "google")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if key != "google-from-prefs" {
		t.Errorf("expected google prefs key, got %q", key)
	}
}

func TestLoadProviderAPIKey_fireworksFromPrefs(t *testing.T) {
	prefs := DefaultPreferences()
	prefs.FireworksAPIKey = "fw-from-prefs"
	t.Setenv("FIREWORKS_API_KEY", "")

	key, err := LoadProviderAPIKey(prefs, "fireworks")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if key != "fw-from-prefs" {
		t.Errorf("expected fireworks prefs key, got %q", key)
	}
}

func TestPreferences_compactionPercents(t *testing.T) {
	p := DefaultPreferences()
	if p.Tier1Percent != 0.65 {
		t.Errorf("Tier1Percent default = %f, want 0.65", p.Tier1Percent)
	}
	if p.Tier3Percent != 0.85 {
		t.Errorf("Tier3Percent default = %f, want 0.85", p.Tier3Percent)
	}
	if p.TailTokenPercent != 0.30 {
		t.Errorf("TailTokenPercent default = %f, want 0.30", p.TailTokenPercent)
	}
}

func TestPreferences_compactionPercentsRoundTrip(t *testing.T) {
	p := DefaultPreferences()
	p.Tier1Percent = 0.50
	p.Tier3Percent = 0.90
	p.TailTokenPercent = 0.25

	data, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	var p2 Preferences
	if err := json.Unmarshal(data, &p2); err != nil {
		t.Fatal(err)
	}
	if p2.Tier1Percent != 0.50 {
		t.Errorf("Tier1Percent round-trip = %f, want 0.50", p2.Tier1Percent)
	}
	if p2.Tier3Percent != 0.90 {
		t.Errorf("Tier3Percent round-trip = %f, want 0.90", p2.Tier3Percent)
	}
	if p2.TailTokenPercent != 0.25 {
		t.Errorf("TailTokenPercent round-trip = %f, want 0.25", p2.TailTokenPercent)
	}

	t.Run("zero value survives round-trip", func(t *testing.T) {
		p := DefaultPreferences()
		p.Tier1Percent = 0.0
		data, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		// Seed with defaults as LoadPreferences does
		p2 := DefaultPreferences()
		if err := json.Unmarshal(data, &p2); err != nil {
			t.Fatal(err)
		}
		if p2.Tier1Percent != 0.0 {
			t.Errorf("Tier1Percent zero round-trip = %f, want 0.0", p2.Tier1Percent)
		}
	})
}

func TestPreferences_ThinkingDefaults(t *testing.T) {
	p := Preferences{}
	if p.ThinkingBudget != 0 {
		t.Fatalf("default ThinkingBudget should be 0 (off), got %d", p.ThinkingBudget)
	}
	if p.ReasoningEffort != "" {
		t.Fatalf("default ReasoningEffort should be empty (auto), got %q", p.ReasoningEffort)
	}
}

func TestPreferences_ThinkingJSON(t *testing.T) {
	in := Preferences{
		ThinkingBudget:  4096,
		ReasoningEffort: "high",
	}
	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(raw), `"thinking_budget":4096`) {
		t.Fatalf("missing thinking_budget in JSON: %s", raw)
	}
	if !strings.Contains(string(raw), `"reasoning_effort":"high"`) {
		t.Fatalf("missing reasoning_effort in JSON: %s", raw)
	}

	var out Preferences
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if out.ThinkingBudget != 4096 || out.ReasoningEffort != "high" {
		t.Fatalf("round-trip lost fields: %+v", out)
	}
}

func TestPreferences_PaneDefaults(t *testing.T) {
	p := DefaultPreferences()
	if !p.TUIRightPaneOpen {
		t.Error("TUIRightPaneOpen should default to true")
	}
}

func TestPreferences_PaneJSON(t *testing.T) {
	in := Preferences{TUIRightPaneOpen: true}
	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	// true should serialize since the field is not omitempty
	if !strings.Contains(string(raw), `"tui_right_pane_open":true`) {
		t.Fatalf("missing tui_right_pane_open=true: %s", raw)
	}
}
