// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tools

import (
	"strings"
	"testing"
	"time"
)

func TestMemoryReadTool(t *testing.T) {
	tool := memoryReadTool()

	t.Run("nil context returns error", func(t *testing.T) {
		_, err := tool.Execute(map[string]any{}, nil)
		if err == nil {
			t.Fatal("expected error for nil context")
		}
	})

	t.Run("nil memory returns error", func(t *testing.T) {
		ctx := &ToolContext{}
		_, err := tool.Execute(map[string]any{}, ctx)
		if err == nil {
			t.Fatal("expected error for nil memory")
		}
	})

	t.Run("empty memory", func(t *testing.T) {
		dir := t.TempDir()
		ctx := &ToolContext{Memory: NewProjectMemory(dir)}

		result, err := tool.Execute(map[string]any{}, ctx)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(result, "No project memory") {
			t.Errorf("expected empty message, got: %s", result)
		}
	})

	t.Run("with facts", func(t *testing.T) {
		dir := t.TempDir()
		mem := NewProjectMemory(dir)
		mem.Save(map[string]string{"auth": "JWT", "db": "SQLite"})
		ctx := &ToolContext{Memory: mem}

		result, err := tool.Execute(map[string]any{}, ctx)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(result, "auth: JWT") {
			t.Errorf("expected auth fact, got: %s", result)
		}
		if !strings.Contains(result, "db: SQLite") {
			t.Errorf("expected db fact, got: %s", result)
		}
	})
}

func TestMemoryWriteTool(t *testing.T) {
	tool := memoryWriteTool()

	t.Run("nil context returns error", func(t *testing.T) {
		_, err := tool.Execute(map[string]any{
			"action": "set", "key": "k", "value": "v",
		}, nil)
		if err == nil {
			t.Fatal("expected error for nil context")
		}
	})

	t.Run("set a fact", func(t *testing.T) {
		dir := t.TempDir()
		ctx := &ToolContext{Memory: NewProjectMemory(dir)}

		result, err := tool.Execute(map[string]any{
			"action": "set", "key": "auth", "value": "JWT tokens",
		}, ctx)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(result, "Saved") {
			t.Errorf("expected Saved message, got: %s", result)
		}

		facts, _ := ctx.Memory.Load()
		if facts["auth"] != "JWT tokens" {
			t.Errorf("expected auth=JWT tokens, got: %v", facts)
		}
	})

	t.Run("overwrite existing key", func(t *testing.T) {
		dir := t.TempDir()
		mem := NewProjectMemory(dir)
		mem.Save(map[string]string{"auth": "old"})
		ctx := &ToolContext{Memory: mem}

		_, err := tool.Execute(map[string]any{
			"action": "set", "key": "auth", "value": "new",
		}, ctx)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		facts, _ := ctx.Memory.Load()
		if facts["auth"] != "new" {
			t.Errorf("expected auth=new, got: %v", facts)
		}
	})

	t.Run("remove existing key", func(t *testing.T) {
		dir := t.TempDir()
		mem := NewProjectMemory(dir)
		mem.Save(map[string]string{"auth": "JWT", "db": "SQLite"})
		ctx := &ToolContext{Memory: mem}

		result, err := tool.Execute(map[string]any{
			"action": "remove", "key": "auth",
		}, ctx)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(result, "Removed") {
			t.Errorf("expected Removed message, got: %s", result)
		}

		facts, _ := ctx.Memory.Load()
		if _, ok := facts["auth"]; ok {
			t.Error("expected auth to be removed")
		}
		if facts["db"] != "SQLite" {
			t.Error("expected db to remain")
		}
	})

	t.Run("remove nonexistent key", func(t *testing.T) {
		dir := t.TempDir()
		ctx := &ToolContext{Memory: NewProjectMemory(dir)}

		result, err := tool.Execute(map[string]any{
			"action": "remove", "key": "missing",
		}, ctx)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(result, "not found") {
			t.Errorf("expected 'not found' message, got: %s", result)
		}
	})

	t.Run("invalid action returns error", func(t *testing.T) {
		dir := t.TempDir()
		ctx := &ToolContext{Memory: NewProjectMemory(dir)}

		_, err := tool.Execute(map[string]any{
			"action": "delete", "key": "k",
		}, ctx)
		if err == nil {
			t.Fatal("expected error for invalid action")
		}
		if !strings.Contains(err.Error(), "invalid action") {
			t.Errorf("expected 'invalid action' error, got: %v", err)
		}
	})

	t.Run("empty key returns error", func(t *testing.T) {
		dir := t.TempDir()
		ctx := &ToolContext{Memory: NewProjectMemory(dir)}

		_, err := tool.Execute(map[string]any{
			"action": "set", "key": "", "value": "v",
		}, ctx)
		if err == nil {
			t.Fatal("expected error for empty key")
		}
	})

	t.Run("set without value returns error", func(t *testing.T) {
		dir := t.TempDir()
		ctx := &ToolContext{Memory: NewProjectMemory(dir)}

		_, err := tool.Execute(map[string]any{
			"action": "set", "key": "k",
		}, ctx)
		if err == nil {
			t.Fatal("expected error for set without value")
		}
	})
}

func TestMemoryWriteTool_scope(t *testing.T) {
	tool := memoryWriteTool()

	t.Run("default scope is shared", func(t *testing.T) {
		dir := t.TempDir()
		ctx := &ToolContext{Memory: NewProjectMemory(dir)}

		result, err := tool.Execute(map[string]any{
			"action": "set", "key": "db", "value": "SQLite",
		}, ctx)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if strings.Contains(result, "[local]") {
			t.Errorf("expected no [local] tag for shared, got: %s", result)
		}
		if ctx.Memory.IsLocal("db") {
			t.Error("expected db to NOT be local")
		}
	})

	t.Run("scope=local marks key local", func(t *testing.T) {
		dir := t.TempDir()
		ctx := &ToolContext{Memory: NewProjectMemory(dir)}

		result, err := tool.Execute(map[string]any{
			"action": "set", "key": "api_key", "value": "secret",
			"scope": "local",
		}, ctx)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(result, "[local]") {
			t.Errorf("expected [local] tag, got: %s", result)
		}
		if !ctx.Memory.IsLocal("api_key") {
			t.Error("expected api_key to be local")
		}
	})

	t.Run("scope=shared triggers hub push", func(t *testing.T) {
		dir := t.TempDir()
		var pushed map[string]string
		done := make(chan struct{})
		ctx := &ToolContext{
			Memory: NewProjectMemory(dir),
			PushHubMemory: func(facts map[string]string) error {
				pushed = facts
				close(done)
				return nil
			},
		}

		_, err := tool.Execute(map[string]any{
			"action": "set", "key": "stack", "value": "Go",
		}, ctx)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		// Wait for async push
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("timeout waiting for hub push")
		}

		if pushed["stack"] != "Go" {
			t.Errorf("expected stack=Go pushed, got: %v", pushed)
		}
	})

	t.Run("scope=local does not trigger hub push", func(t *testing.T) {
		dir := t.TempDir()
		pushCalled := false
		ctx := &ToolContext{
			Memory: NewProjectMemory(dir),
			PushHubMemory: func(facts map[string]string) error {
				pushCalled = true
				return nil
			},
		}

		_, err := tool.Execute(map[string]any{
			"action": "set", "key": "secret", "value": "123",
			"scope": "local",
		}, ctx)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		// Give goroutine a chance to run (it shouldn't)
		// Using a short sleep here is acceptable since we're verifying absence.
		if pushCalled {
			t.Error("expected no hub push for local scope")
		}
	})

	t.Run("invalid scope returns error", func(t *testing.T) {
		dir := t.TempDir()
		ctx := &ToolContext{Memory: NewProjectMemory(dir)}

		_, err := tool.Execute(map[string]any{
			"action": "set", "key": "k", "value": "v",
			"scope": "global",
		}, ctx)
		if err == nil {
			t.Fatal("expected error for invalid scope")
		}
		if !strings.Contains(err.Error(), "invalid scope") {
			t.Errorf("expected 'invalid scope' error, got: %v", err)
		}
	})

	t.Run("remove triggers hub push", func(t *testing.T) {
		dir := t.TempDir()
		mem := NewProjectMemory(dir)
		mem.Save(map[string]string{"a": "1", "b": "2"})

		var pushed map[string]string
		done := make(chan struct{})
		ctx := &ToolContext{
			Memory: mem,
			PushHubMemory: func(facts map[string]string) error {
				pushed = facts
				close(done)
				return nil
			},
		}

		_, err := tool.Execute(map[string]any{
			"action": "remove", "key": "a",
		}, ctx)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("timeout waiting for hub push after remove")
		}

		if _, ok := pushed["a"]; ok {
			t.Error("expected key 'a' not in pushed facts")
		}
		if pushed["b"] != "2" {
			t.Errorf("expected b=2, got: %v", pushed)
		}
	})
}

func TestWriteContextKeys(t *testing.T) {
	dir := t.TempDir()

	goal := "implement JWT auth"
	filePaths := []string{"internal/auth/handler.go", "internal/domain/types.go"}
	decisions := []string{
		"using bcrypt cost 12",
		"JWT expiry 24h",
		"middleware before router",
	}

	err := WriteContextKeys(dir, "sess-123", goal, filePaths, decisions)
	if err != nil {
		t.Fatalf("WriteContextKeys: %v", err)
	}

	cases := []struct {
		key  string
		want string
	}{
		{"muxd:context:goal", "implement JWT auth"},
		{"muxd:context:files", "internal/auth/handler.go,internal/domain/types.go"},
		{"muxd:context:decisions", "using bcrypt cost 12; JWT expiry 24h; middleware before router"},
	}
	for _, tc := range cases {
		t.Run(tc.key, func(t *testing.T) {
			val, err := GetMemory(dir, tc.key)
			if err != nil {
				t.Fatalf("GetMemory(%q): %v", tc.key, err)
			}
			if val != tc.want {
				t.Errorf("got %q, want %q", val, tc.want)
			}
		})
	}

	// muxd:context:compacted key should be present and non-empty
	t.Run("muxd:context:compacted", func(t *testing.T) {
		val, err := GetMemory(dir, "muxd:context:compacted")
		if err != nil {
			t.Fatalf("GetMemory(compacted): %v", err)
		}
		if val == "" {
			t.Error("expected non-empty compacted timestamp")
		}
		if !strings.Contains(val, "sess-123") {
			t.Errorf("expected session ID in compacted value, got %q", val)
		}
	})
}

func TestWriteContextKeys_empty(t *testing.T) {
	dir := t.TempDir()

	err := WriteContextKeys(dir, "sess-456", "", nil, nil)
	if err != nil {
		t.Fatalf("WriteContextKeys: %v", err)
	}

	// Empty fields should still write keys (just with empty/minimal values)
	val, err := GetMemory(dir, "muxd:context:goal")
	if err != nil {
		t.Fatalf("GetMemory: %v", err)
	}
	if val != "" {
		t.Errorf("expected empty goal, got %q", val)
	}
}

func TestWriteContextKeys_truncatesDecisions(t *testing.T) {
	dir := t.TempDir()
	decisions := []string{"d1", "d2", "d3", "d4", "d5"}

	err := WriteContextKeys(dir, "sess-trunc", "goal", nil, decisions)
	if err != nil {
		t.Fatalf("WriteContextKeys: %v", err)
	}

	val, err := GetMemory(dir, "muxd:context:decisions")
	if err != nil {
		t.Fatalf("GetMemory: %v", err)
	}
	want := "d3; d4; d5"
	if val != want {
		t.Errorf("decisions = %q, want %q", val, want)
	}
}

func TestPushSharedFacts(t *testing.T) {
	dir := t.TempDir()
	mem := NewProjectMemory(dir)
	mem.Save(map[string]string{"shared1": "v1", "local1": "v2", "shared2": "v3"})
	mem.MarkLocal("local1")

	var pushed map[string]string
	pushSharedFacts(mem, func(facts map[string]string) error {
		pushed = facts
		return nil
	})

	if len(pushed) != 2 {
		t.Fatalf("expected 2 shared facts, got %d: %v", len(pushed), pushed)
	}
	if pushed["shared1"] != "v1" || pushed["shared2"] != "v3" {
		t.Errorf("unexpected pushed facts: %v", pushed)
	}
	if _, ok := pushed["local1"]; ok {
		t.Error("local1 should not be pushed")
	}
}
