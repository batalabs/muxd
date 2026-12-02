// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/zalando/go-keyring"
)

func TestConfigFilePath(t *testing.T) {
	orig := configDirOverride
	configDirOverride = "/tmp/test-muxd"
	t.Cleanup(func() { configDirOverride = orig })

	got := ConfigFilePath()
	want := filepath.Join("/tmp/test-muxd", "config.json")
	if got != want {
		t.Errorf("ConfigFilePath() = %q, want %q", got, want)
	}
}

func TestPreferencesFilePath(t *testing.T) {
	orig := configDirOverride
	configDirOverride = "/tmp/test-muxd"
	t.Cleanup(func() { configDirOverride = orig })

	got := PreferencesFilePath()
	want := filepath.Join("/tmp/test-muxd", "config.json")
	if got != want {
		t.Errorf("PreferencesFilePath() = %q, want %q", got, want)
	}
}

func TestMergePreferences(t *testing.T) {
	t.Run("copies non-empty fields from src to dst", func(t *testing.T) {
		dst := DefaultPreferences()
		dst.AnthropicAPIKey = "old-key"
		dst.Model = "old-model"

		src := DefaultPreferences()
		src.Model = "new-model"
		src.OpenAIAPIKey = "openai-key"
		// Leave AnthropicAPIKey empty in src

		mergePreferences(&dst, &src)

		if dst.Model != "new-model" {
			t.Errorf("expected model to be overwritten, got %q", dst.Model)
		}
		if dst.OpenAIAPIKey != "openai-key" {
			t.Errorf("expected openai key to be set, got %q", dst.OpenAIAPIKey)
		}
		if dst.AnthropicAPIKey != "old-key" {
			t.Errorf("expected anthropic key to be preserved, got %q", dst.AnthropicAPIKey)
		}
	})

	t.Run("copies boolean fields from src", func(t *testing.T) {
		dst := DefaultPreferences()
		dst.FooterTokens = true

		src := DefaultPreferences()
		src.FooterTokens = false

		mergePreferences(&dst, &src)

		if dst.FooterTokens {
			t.Error("expected FooterTokens to be false from src")
		}
	})

	t.Run("all provider keys merge", func(t *testing.T) {
		dst := DefaultPreferences()
		src := DefaultPreferences()
		src.ZAIAPIKey = "zai"
		src.GrokAPIKey = "grok"
		src.MistralAPIKey = "mistral"
		src.GoogleAPIKey = "google"
		src.FireworksAPIKey = "fireworks"
		src.BraveAPIKey = "brave"
		src.SchedulerAllowedTools = "bash"
		src.ToolsDisabled = "web_fetch"
		src.OllamaURL = "http://localhost:11434"

		mergePreferences(&dst, &src)

		if dst.ZAIAPIKey != "zai" {
			t.Errorf("ZAIAPIKey = %q", dst.ZAIAPIKey)
		}
		if dst.GrokAPIKey != "grok" {
			t.Errorf("GrokAPIKey = %q", dst.GrokAPIKey)
		}
		if dst.MistralAPIKey != "mistral" {
			t.Errorf("MistralAPIKey = %q", dst.MistralAPIKey)
		}
		if dst.GoogleAPIKey != "google" {
			t.Errorf("GoogleAPIKey = %q", dst.GoogleAPIKey)
		}
		if dst.FireworksAPIKey != "fireworks" {
			t.Errorf("FireworksAPIKey = %q", dst.FireworksAPIKey)
		}
		if dst.BraveAPIKey != "brave" {
			t.Errorf("BraveAPIKey = %q", dst.BraveAPIKey)
		}
		if dst.OllamaURL != "http://localhost:11434" {
			t.Errorf("OllamaURL = %q", dst.OllamaURL)
		}
	})
}

func TestLoadPreferences(t *testing.T) {
	t.Run("returns defaults when no config dir", func(t *testing.T) {
		orig := configDirOverride
		configDirOverride = ""
		t.Cleanup(func() { configDirOverride = orig })

		// Temporarily clear HOME to make ConfigDir return ""
		// This is tricky -instead just test with a nonexistent dir
		// so ReadFile fails gracefully
		configDirOverride = filepath.Join(t.TempDir(), "nonexistent")
		p := LoadPreferences()
		if !p.FooterTokens {
			t.Error("expected default FooterTokens=true")
		}
	})

	t.Run("loads from config.json", func(t *testing.T) {
		dir := t.TempDir()
		orig := configDirOverride
		configDirOverride = dir
		t.Cleanup(func() { configDirOverride = orig })

		data, _ := json.Marshal(Preferences{
			Model:     "gpt-4o",
			OllamaURL: "http://localhost:11434",
			FooterCwd: false,
		})
		os.WriteFile(filepath.Join(dir, "config.json"), data, 0o600)

		p := LoadPreferences()
		if p.Model != "gpt-4o" {
			t.Errorf("expected model=gpt-4o, got %q", p.Model)
		}
		if p.OllamaURL != "http://localhost:11434" {
			t.Errorf("expected ollama url, got %q", p.OllamaURL)
		}
	})

	t.Run("loads a config that still has removed shared-token keys", func(t *testing.T) {
		dir := t.TempDir()
		orig := configDirOverride
		configDirOverride = dir
		t.Cleanup(func() { configDirOverride = orig })

		old := `{"model":"gpt-4o","hub_bind_address":"0.0.0.0","hub_auth_token":"old-hub","hub_url":"http://hub:4097","hub_node_token":"old-node","hub_node_name":"w1"}`
		if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(old), 0o600); err != nil {
			t.Fatal(err)
		}
		if p := LoadPreferences(); p.Model != "gpt-4o" {
			t.Errorf("model = %q, want gpt-4o", p.Model)
		}
	})

	t.Run("merges legacy preferences.json", func(t *testing.T) {
		dir := t.TempDir()
		orig := configDirOverride
		configDirOverride = dir
		t.Cleanup(func() { configDirOverride = orig })

		// Write config.json with one value
		configData, _ := json.Marshal(Preferences{Model: "old-model"})
		os.WriteFile(filepath.Join(dir, "config.json"), configData, 0o600)

		// Write legacy preferences.json with another value (should override)
		legacyData := []byte(`{"model":"legacy-model","openai_api_key":"sk-legacy"}`)
		os.WriteFile(filepath.Join(dir, "preferences.json"), legacyData, 0o600)

		p := LoadPreferences()

		// Legacy values should win
		if p.Model != "legacy-model" {
			t.Errorf("expected legacy model, got %q", p.Model)
		}
		if p.OpenAIAPIKey != "sk-legacy" {
			t.Errorf("expected legacy openai key, got %q", p.OpenAIAPIKey)
		}

		// Legacy file should be removed
		if _, err := os.Stat(filepath.Join(dir, "preferences.json")); !os.IsNotExist(err) {
			t.Error("expected legacy preferences.json to be removed")
		}
	})

	t.Run("handles invalid config.json gracefully", func(t *testing.T) {
		dir := t.TempDir()
		orig := configDirOverride
		configDirOverride = dir
		t.Cleanup(func() { configDirOverride = orig })

		// Write invalid JSON
		os.WriteFile(filepath.Join(dir, "config.json"), []byte("{invalid}"), 0o600)

		p := LoadPreferences()
		// Should return defaults without panic
		if !p.FooterTokens {
			t.Error("expected default FooterTokens=true after bad JSON")
		}
	})

	t.Run("sanitizes loaded preferences", func(t *testing.T) {
		dir := t.TempDir()
		orig := configDirOverride
		configDirOverride = dir
		t.Cleanup(func() { configDirOverride = orig })

		// Write config with null-byte-contaminated key
		data, _ := json.Marshal(Preferences{AnthropicAPIKey: "\x00sk-ant-dirty"})
		os.WriteFile(filepath.Join(dir, "config.json"), data, 0o600)

		p := LoadPreferences()
		if strings.Contains(p.AnthropicAPIKey, "\x00") {
			t.Error("expected null bytes to be sanitized")
		}
	})
}

func TestSavePreferences(t *testing.T) {
	t.Run("writes and reads back correctly", func(t *testing.T) {
		dir := t.TempDir()
		orig := configDirOverride
		configDirOverride = dir
		t.Cleanup(func() { configDirOverride = orig })

		keyring.MockInit()
		p := DefaultPreferences()
		p.Model = "claude-sonnet-4-6"
		p.AnthropicAPIKey = "sk-ant-test"

		if err := SavePreferences(p); err != nil {
			t.Fatalf("SavePreferences: %v", err)
		}

		// Read back
		data, err := os.ReadFile(filepath.Join(dir, "config.json"))
		if err != nil {
			t.Fatalf("read config: %v", err)
		}
		var loaded Preferences
		if err := json.Unmarshal(data, &loaded); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if loaded.Model != "claude-sonnet-4-6" {
			t.Errorf("expected model, got %q", loaded.Model)
		}
		if strings.Contains(string(data), "sk-ant-test") {
			t.Errorf("config.json holds the API key:\n%s", data)
		}
		if got := StoredSecret(LoadPreferences(), "anthropic.api_key"); got != "sk-ant-test" {
			t.Errorf("expected api key from the credential store, got %q", got)
		}
	})

	t.Run("restricts an existing world-readable file", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("file permission bits not meaningful on Windows")
		}
		dir := t.TempDir()
		orig := configDirOverride
		configDirOverride = dir
		t.Cleanup(func() { configDirOverride = orig })
		path := filepath.Join(dir, "config.json")
		if err := os.WriteFile(path, []byte("{}"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, 0o644); err != nil {
			t.Fatal(err)
		}

		p := DefaultPreferences()
		p.AnthropicAPIKey = "sk-ant-test"
		if err := SavePreferences(p); err != nil {
			t.Fatalf("SavePreferences: %v", err)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Errorf("config file permissions = %o, want 0600", perm)
		}
	})

	t.Run("replaces an existing file without leaving temp files", func(t *testing.T) {
		dir := t.TempDir()
		orig := configDirOverride
		configDirOverride = dir
		t.Cleanup(func() { configDirOverride = orig })
		for _, model := range []string{"first", "second"} {
			p := DefaultPreferences()
			p.Model = model
			if err := SavePreferences(p); err != nil {
				t.Fatalf("SavePreferences(%s): %v", model, err)
			}
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 1 || entries[0].Name() != "config.json" {
			t.Errorf("config dir entries = %v, want only config.json", entries)
		}
		var loaded Preferences
		data, err := os.ReadFile(filepath.Join(dir, "config.json"))
		if err != nil || json.Unmarshal(data, &loaded) != nil || loaded.Model != "second" {
			t.Errorf("config.json not replaced: %s (%v)", data, err)
		}
	})

	t.Run("returns error when config dir empty", func(t *testing.T) {
		orig := configDirOverride
		configDirOverride = ""
		t.Cleanup(func() { configDirOverride = orig })

		// Without a home directory ConfigDir returns "". Clearing it also keeps
		// this test from overwriting the real ~/.config/muxd/config.json.
		t.Setenv("HOME", "")
		t.Setenv("USERPROFILE", "")
		if ConfigDir() != "" {
			t.Skip("home directory still resolvable on this platform")
		}
		if err := SavePreferences(DefaultPreferences()); err == nil {
			t.Fatal("expected error when the config directory cannot be determined")
		}
	})
}

func TestWarnInsecurePermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("permission check not applicable on Windows")
	}

	t.Run("does not warn for 0600", func(t *testing.T) {
		f := filepath.Join(t.TempDir(), "secure.json")
		os.WriteFile(f, []byte("{}"), 0o600)

		// Capture stderr -just verify no panic
		warnInsecurePermissions(f)
	})

	t.Run("handles nonexistent file", func(t *testing.T) {
		warnInsecurePermissions("/nonexistent/file.json")
		// Should not panic
	})
}

func TestApplyEnvOverrides(t *testing.T) {
	// Clear inherited MUXD_* env vars so the developer's real shell environment
	// doesn't leak into the test (audit finding F-130). t.Setenv with empty string
	// is recognized as "unset" by applyEnvOverrides because it checks v != "".
	for _, name := range []string{
		"MUXD_MODEL",
		"MUXD_PROVIDER",
		"MUXD_BIND",
	} {
		t.Setenv(name, "")
	}

	tests := []struct {
		name     string
		envVars  map[string]string
		initial  Preferences
		expected Preferences
	}{
		{
			name:     "MUXD_MODEL overrides config model",
			envVars:  map[string]string{"MUXD_MODEL": "claude-sonnet"},
			initial:  Preferences{Model: "gpt-4o"},
			expected: Preferences{Model: "claude-sonnet"},
		},
		{
			name:     "MUXD_PROVIDER overrides config provider",
			envVars:  map[string]string{"MUXD_PROVIDER": "openai"},
			initial:  Preferences{Provider: "anthropic"},
			expected: Preferences{Provider: "openai"},
		},
		{
			name:     "MUXD_BIND overrides daemon bind address",
			envVars:  map[string]string{"MUXD_BIND": "0.0.0.0"},
			initial:  Preferences{DaemonBindAddress: "localhost"},
			expected: Preferences{DaemonBindAddress: "0.0.0.0"},
		},
		{
			name:     "empty env vars do not override",
			envVars:  map[string]string{"MUXD_MODEL": ""},
			initial:  Preferences{Model: "gpt-4o"},
			expected: Preferences{Model: "gpt-4o"},
		},
		{
			name:     "multiple env vars at once",
			envVars:  map[string]string{"MUXD_MODEL": "claude-sonnet", "MUXD_BIND": "0.0.0.0"},
			initial:  Preferences{Model: "gpt-4o", DaemonBindAddress: "localhost"},
			expected: Preferences{Model: "claude-sonnet", DaemonBindAddress: "0.0.0.0"},
		},
		{
			name:     "no env vars preserves config",
			envVars:  map[string]string{},
			initial:  Preferences{Model: "gpt-4o", DaemonBindAddress: "localhost"},
			expected: Preferences{Model: "gpt-4o", DaemonBindAddress: "localhost"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for k, v := range tt.envVars {
				t.Setenv(k, v)
			}

			got := applyEnvOverrides(tt.initial)

			if got.Model != tt.expected.Model {
				t.Errorf("Model = %q, want %q", got.Model, tt.expected.Model)
			}
			if got.Provider != tt.expected.Provider {
				t.Errorf("Provider = %q, want %q", got.Provider, tt.expected.Provider)
			}
			if got.DaemonBindAddress != tt.expected.DaemonBindAddress {
				t.Errorf("DaemonBindAddress = %q, want %q", got.DaemonBindAddress, tt.expected.DaemonBindAddress)
			}
		})
	}
}
