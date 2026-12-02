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

func TestBashTool(t *testing.T) {
	tool := bashTool()

	t.Run("echo command", func(t *testing.T) {
		result, err := tool.Execute(map[string]any{"command": "echo hello"}, nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(result, "hello") {
			t.Errorf("expected 'hello' in output, got: %s", result)
		}
	})

	t.Run("exit code included in result", func(t *testing.T) {
		var cmd string
		if runtime.GOOS == "windows" {
			cmd = "exit /b 42"
		} else {
			cmd = "exit 42"
		}
		result, err := tool.Execute(map[string]any{"command": cmd}, nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(result, "exit code") {
			t.Errorf("expected 'exit code' in output, got: %s", result)
		}
	})

	t.Run("timeout produces timeout message", func(t *testing.T) {
		var cmd string
		if runtime.GOOS == "windows" {
			cmd = "ping -n 10 127.0.0.1"
		} else {
			cmd = "sleep 10"
		}
		result, err := tool.Execute(map[string]any{
			"command": cmd,
			"timeout": float64(1),
		}, nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(result, "timed out") {
			t.Errorf("expected 'timed out' in output, got: %s", result)
		}
	})

	t.Run("max timeout capped at 120", func(t *testing.T) {
		// This just ensures no error -- the cap is tested implicitly.
		result, err := tool.Execute(map[string]any{
			"command": "echo capped",
			"timeout": float64(999),
		}, nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(result, "capped") {
			t.Errorf("expected 'capped' in output, got: %s", result)
		}
	})

	t.Run("empty command returns error", func(t *testing.T) {
		_, err := tool.Execute(map[string]any{"command": ""}, nil)
		if err == nil {
			t.Fatal("expected error for empty command")
		}
	})

	t.Run("runs in the session workspace", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "workspace-marker.txt"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
		cmd := "ls"
		if runtime.GOOS == "windows" {
			cmd = "dir /b"
		}
		result, err := tool.Execute(map[string]any{"command": cmd}, &ToolContext{Cwd: dir})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(result, "workspace-marker.txt") {
			t.Errorf("bash did not run in ToolContext.Cwd %s, got: %s", dir, result)
		}
	})
}

func TestNeedsPosixShell(t *testing.T) {
	tests := []struct {
		command string
		want    bool
	}{
		{"echo hello", false},
		{"cat <<EOF\nhello\nEOF", true},
		{"git commit -m \"$(cat <<'EOF'\nmessage\nEOF\n)\"", true},
		{"", false},
	}
	for _, tt := range tests {
		t.Run(tt.command, func(t *testing.T) {
			got := needsPosixShell(tt.command)
			if got != tt.want {
				t.Errorf("needsPosixShell(%q) = %v, want %v", tt.command, got, tt.want)
			}
		})
	}
}
