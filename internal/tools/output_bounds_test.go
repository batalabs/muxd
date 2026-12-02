// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tools

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestFileReadBoundsSizeAndOffset(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "small.txt")
	if err := os.WriteFile(path, []byte("visible\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	result, err := fileReadTool().Execute(map[string]any{"path": path, "offset": float64(1e60), "limit": float64(1e60)}, nil)
	if err != nil || result != "" {
		t.Fatalf("an offset after EOF should return no data: %v", err)
	}
	if err := os.Truncate(path, maxFileRead+1); err != nil {
		t.Fatal(err)
	}
	if _, err := fileReadTool().Execute(map[string]any{"path": path}, nil); err == nil {
		t.Fatal("oversize input was accepted")
	}
}

func TestGrepKeepsProtectedConfigOutOfResults(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	dir := filepath.Join(home, ".config", "muxd")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, contents := range map[string]string{filepath.Join(dir, "config.json"): "fixture-private", filepath.Join(home, "public.json"): "fixture-public"} {
		if err := os.WriteFile(name, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	private, err := grepTool().Execute(map[string]any{"path": dir, "pattern": "fixture"}, nil)
	if err != nil || strings.Contains(private, "fixture-private") {
		t.Fatalf("grep exposed protected configuration: %v", err)
	}
	result, err := grepTool().Execute(map[string]any{"path": filepath.Join(home, "public.json"), "pattern": "fixture"}, nil)
	if err != nil || !strings.Contains(result, "fixture-public") {
		t.Fatalf("grep lost ordinary workspace output: %v", err)
	}
}

func TestCustomToolOutputIsBounded(t *testing.T) {
	command := "yes 0123456789012345678901234567890 | head -n 4000"
	if runtime.GOOS == "windows" {
		command = "for /L %i in (1,1,4000) do @echo 0123456789012345678901234567890"
	}
	reg := NewCustomToolRegistry()
	if err := reg.Register(&CustomToolDef{Name: "noisy", Command: command}); err != nil {
		t.Fatal(err)
	}
	out, err := reg.Execute("noisy", nil, t.TempDir())
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if len(out) > maxToolText+64 {
		t.Errorf("custom tool returned %d bytes, want at most about %d", len(out), maxToolText)
	}
	if !strings.Contains(out, "truncated") {
		t.Error("expected a truncation marker on oversized output")
	}
}

func TestGlobToolUsesWorkspace(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "workspace-marker.txt"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := globTool().Execute(map[string]any{"pattern": "*.txt"}, &ToolContext{Cwd: dir})
	if err != nil {
		t.Fatalf("glob: %v", err)
	}
	if !strings.Contains(out, "workspace-marker.txt") {
		t.Errorf("glob did not search ToolContext.Cwd %s, got: %s", dir, out)
	}
}
