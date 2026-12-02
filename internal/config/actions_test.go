// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package config

import (
	"strings"
	"testing"
)

func TestExecuteConfigAction(t *testing.T) {
	t.Run("show returns all groups", func(t *testing.T) {
		p := DefaultPreferences()
		result, err := ExecuteConfigAction(&p, []string{"show"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(result, "Models:") {
			t.Error("expected 'Models:' in output")
		}
		if !strings.Contains(result, "Theme:") {
			t.Error("expected 'Theme:' in output")
		}
	})

	t.Run("default is show", func(t *testing.T) {
		p := DefaultPreferences()
		result, err := ExecuteConfigAction(&p, nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(result, "Models:") {
			t.Error("expected show output for empty args")
		}
	})

	t.Run("models group", func(t *testing.T) {
		p := DefaultPreferences()
		result, err := ExecuteConfigAction(&p, []string{"models"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(result, "Models:") {
			t.Error("expected 'Models:' in output")
		}
		if strings.Contains(result, "Theme:") {
			t.Error("should only show models group")
		}
	})

	t.Run("tools group", func(t *testing.T) {
		p := DefaultPreferences()
		result, err := ExecuteConfigAction(&p, []string{"tools"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(result, "Tools:") {
			t.Error("expected 'Tools:' in output")
		}
	})

	t.Run("theme group", func(t *testing.T) {
		p := DefaultPreferences()
		result, err := ExecuteConfigAction(&p, []string{"theme"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(result, "Theme:") {
			t.Error("expected 'Theme:' in output")
		}
	})

	t.Run("set updates and saves", func(t *testing.T) {
		dir := t.TempDir()
		orig := configDirOverride
		configDirOverride = dir
		t.Cleanup(func() { configDirOverride = orig })

		p := DefaultPreferences()
		result, err := ExecuteConfigAction(&p, []string{"set", "model", "gpt-4o"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(result, "Set model") {
			t.Errorf("expected confirmation, got %q", result)
		}
		if p.Model != "gpt-4o" {
			t.Errorf("expected model to be updated, got %q", p.Model)
		}
	})

	t.Run("set with insufficient args returns error", func(t *testing.T) {
		p := DefaultPreferences()
		_, err := ExecuteConfigAction(&p, []string{"set", "model"})
		if err == nil {
			t.Fatal("expected error for insufficient args")
		}
	})

	t.Run("set invalid key returns error", func(t *testing.T) {
		p := DefaultPreferences()
		_, err := ExecuteConfigAction(&p, []string{"set", "bad.key", "value"})
		if err == nil {
			t.Fatal("expected error for invalid key")
		}
	})

	t.Run("reset restores defaults", func(t *testing.T) {
		dir := t.TempDir()
		orig := configDirOverride
		configDirOverride = dir
		t.Cleanup(func() { configDirOverride = orig })

		p := DefaultPreferences()
		p.Model = "custom-model"
		p.FooterTokens = false

		result, err := ExecuteConfigAction(&p, []string{"reset"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(result, "reset") {
			t.Errorf("expected reset confirmation, got %q", result)
		}
		if p.Model != "" {
			t.Errorf("expected model to be reset, got %q", p.Model)
		}
		if !p.FooterTokens {
			t.Error("expected FooterTokens to be reset to true")
		}
	})

	t.Run("unknown subcommand returns error", func(t *testing.T) {
		p := DefaultPreferences()
		_, err := ExecuteConfigAction(&p, []string{"badcmd"})
		if err == nil {
			t.Fatal("expected error for unknown subcommand")
		}
		if !strings.Contains(err.Error(), "usage:") {
			t.Errorf("expected usage in error, got %q", err.Error())
		}
	})
}

func TestFormatConfigGroups(t *testing.T) {
	groups := []ConfigGroup{
		{
			Name: "test",
			Entries: []PrefEntry{
				{Key: "foo", Value: "bar"},
				{Key: "baz", Value: "(not set)"},
			},
		},
	}

	result := FormatConfigGroups(groups)
	if !strings.Contains(result, "Test:") {
		t.Error("expected capitalized group name")
	}
	if !strings.Contains(result, "foo") {
		t.Error("expected key 'foo' in output")
	}
	if !strings.Contains(result, "bar") {
		t.Error("expected value 'bar' in output")
	}
	if !strings.Contains(result, "/config set") {
		t.Error("expected usage hint in output")
	}
}

func TestFormatConfigGroups_multipleGroups(t *testing.T) {
	groups := []ConfigGroup{
		{Name: "alpha", Entries: []PrefEntry{{Key: "a", Value: "1"}}},
		{Name: "beta", Entries: []PrefEntry{{Key: "b", Value: "2"}}},
	}

	result := FormatConfigGroups(groups)
	if !strings.Contains(result, "Alpha:") {
		t.Error("expected 'Alpha:'")
	}
	if !strings.Contains(result, "Beta:") {
		t.Error("expected 'Beta:'")
	}
}
