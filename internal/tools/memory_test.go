// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tools

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProjectMemory_LoadSave(t *testing.T) {
	t.Run("roundtrip save and load", func(t *testing.T) {
		dir := t.TempDir()
		m := NewProjectMemory(dir)

		facts := map[string]string{
			"auth":     "JWT tokens",
			"database": "SQLite WAL",
		}
		if err := m.Save(facts); err != nil {
			t.Fatalf("Save: %v", err)
		}

		got, err := m.Load()
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if got["auth"] != "JWT tokens" || got["database"] != "SQLite WAL" {
			t.Errorf("roundtrip mismatch: %v", got)
		}
	})

	t.Run("missing file returns empty map", func(t *testing.T) {
		dir := t.TempDir()
		m := NewProjectMemory(dir)

		got, err := m.Load()
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if len(got) != 0 {
			t.Errorf("expected empty map, got: %v", got)
		}
	})

	t.Run("creates .muxd directory", func(t *testing.T) {
		dir := t.TempDir()
		m := NewProjectMemory(dir)

		if err := m.Save(map[string]string{"key": "val"}); err != nil {
			t.Fatalf("Save: %v", err)
		}

		info, err := os.Stat(filepath.Join(dir, ".muxd"))
		if err != nil {
			t.Fatalf("expected .muxd dir: %v", err)
		}
		if !info.IsDir() {
			t.Error("expected .muxd to be a directory")
		}
	})

	t.Run("atomic write produces valid JSON", func(t *testing.T) {
		dir := t.TempDir()
		m := NewProjectMemory(dir)

		if err := m.Save(map[string]string{"k": "v"}); err != nil {
			t.Fatalf("Save: %v", err)
		}

		data, err := os.ReadFile(filepath.Join(dir, ".muxd", "memory.json"))
		if err != nil {
			t.Fatalf("ReadFile: %v", err)
		}

		var mf struct {
			Facts map[string]string `json:"facts"`
		}
		if err := json.Unmarshal(data, &mf); err != nil {
			t.Fatalf("Unmarshal: %v", err)
		}
		if mf.Facts["k"] != "v" {
			t.Errorf("expected k=v, got: %v", mf.Facts)
		}
	})

	t.Run("overwrite existing facts", func(t *testing.T) {
		dir := t.TempDir()
		m := NewProjectMemory(dir)

		m.Save(map[string]string{"a": "1"})
		m.Save(map[string]string{"b": "2"})

		got, _ := m.Load()
		if _, ok := got["a"]; ok {
			t.Error("expected key 'a' to be gone after overwrite")
		}
		if got["b"] != "2" {
			t.Errorf("expected b=2, got: %v", got)
		}
	})
}

func TestProjectMemory_FormatForPrompt(t *testing.T) {
	t.Run("empty returns empty string", func(t *testing.T) {
		dir := t.TempDir()
		m := NewProjectMemory(dir)

		result := m.FormatForPrompt()
		if result != "" {
			t.Errorf("expected empty string, got: %q", result)
		}
	})

	t.Run("with facts returns sorted key-value lines", func(t *testing.T) {
		dir := t.TempDir()
		m := NewProjectMemory(dir)
		m.Save(map[string]string{
			"database": "SQLite",
			"auth":     "JWT",
		})

		result := m.FormatForPrompt()
		if !strings.HasPrefix(result, "auth: JWT") {
			t.Errorf("expected auth first (sorted), got: %q", result)
		}
		if !strings.Contains(result, "database: SQLite") {
			t.Errorf("expected database line, got: %q", result)
		}
	})
}

func TestProjectMemory_LocalKeys(t *testing.T) {
	dir := t.TempDir()
	pm := NewProjectMemory(dir)

	facts := map[string]string{"shared_key": "value1", "local_key": "value2"}
	if err := pm.Save(facts); err != nil {
		t.Fatal(err)
	}
	if err := pm.MarkLocal("local_key"); err != nil {
		t.Fatal(err)
	}

	// Verify local keys persisted
	localKeys := pm.LocalKeys()
	if len(localKeys) != 1 || localKeys[0] != "local_key" {
		t.Errorf("expected [local_key], got %v", localKeys)
	}

	// IsLocal check
	if !pm.IsLocal("local_key") {
		t.Error("expected local_key to be local")
	}
	if pm.IsLocal("shared_key") {
		t.Error("expected shared_key to not be local")
	}

	// MarkLocal is idempotent
	if err := pm.MarkLocal("local_key"); err != nil {
		t.Fatal(err)
	}
	if len(pm.LocalKeys()) != 1 {
		t.Error("expected MarkLocal to be idempotent")
	}
}

func TestProjectMemory_MergeHub(t *testing.T) {
	dir := t.TempDir()
	pm := NewProjectMemory(dir)

	// Set up local state
	local := map[string]string{"local_secret": "abc", "stack": "old"}
	pm.Save(local)
	pm.MarkLocal("local_secret")

	// Merge hub facts -hub wins on shared keys, local_keys preserved
	hubFacts := map[string]string{"stack": "Go+SQLite", "hub_only": "yes"}
	if err := pm.MergeHub(hubFacts); err != nil {
		t.Fatal(err)
	}

	facts, _ := pm.Load()
	if facts["stack"] != "Go+SQLite" {
		t.Errorf("expected hub to win on shared key, got %s", facts["stack"])
	}
	if facts["hub_only"] != "yes" {
		t.Error("expected hub_only key")
	}
	if facts["local_secret"] != "abc" {
		t.Error("expected local_secret preserved")
	}

	// Verify local_keys still tracked
	if !pm.IsLocal("local_secret") {
		t.Error("expected local_secret still local after merge")
	}
}

func TestProjectMemory_MergeHub_noOverwriteLocal(t *testing.T) {
	dir := t.TempDir()
	pm := NewProjectMemory(dir)

	pm.Save(map[string]string{"api_key": "secret123"})
	pm.MarkLocal("api_key")

	// Hub tries to overwrite local key
	err := pm.MergeHub(map[string]string{"api_key": "hub_value"})
	if err != nil {
		t.Fatal(err)
	}

	facts, _ := pm.Load()
	if facts["api_key"] != "secret123" {
		t.Errorf("expected local key preserved, got %s", facts["api_key"])
	}
}

func TestProjectMemory_SavePreservesLocalKeys(t *testing.T) {
	dir := t.TempDir()
	pm := NewProjectMemory(dir)

	pm.Save(map[string]string{"a": "1"})
	pm.MarkLocal("a")

	// Save again with different facts -local_keys should be preserved
	pm.Save(map[string]string{"b": "2"})

	if !pm.IsLocal("a") {
		t.Error("expected local_keys preserved after Save")
	}
}
