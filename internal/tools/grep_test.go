// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGrepTool(t *testing.T) {
	tool := grepTool()

	t.Run("basic match", func(t *testing.T) {
		dir := t.TempDir()
		os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hello world\ngoodbye world\n"), 0o644)

		result, err := tool.Execute(map[string]any{
			"pattern": "hello",
			"path":    dir,
		}, nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(result, "hello world") {
			t.Errorf("expected match, got: %s", result)
		}
		if !strings.Contains(result, ":1:") {
			t.Errorf("expected line number 1, got: %s", result)
		}
	})

	t.Run("include filter", func(t *testing.T) {
		dir := t.TempDir()
		os.WriteFile(filepath.Join(dir, "a.go"), []byte("func main\n"), 0o644)
		os.WriteFile(filepath.Join(dir, "b.txt"), []byte("func main\n"), 0o644)

		result, err := tool.Execute(map[string]any{
			"pattern": "func",
			"path":    dir,
			"include": "*.go",
		}, nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(result, "a.go") {
			t.Errorf("expected a.go in results, got: %s", result)
		}
		if strings.Contains(result, "b.txt") {
			t.Errorf("should not contain b.txt, got: %s", result)
		}
	})

	t.Run("invalid regex returns error", func(t *testing.T) {
		_, err := tool.Execute(map[string]any{
			"pattern": "[invalid",
		}, nil)
		if err == nil {
			t.Fatal("expected error for invalid regex")
		}
		if !strings.Contains(err.Error(), "invalid regex") {
			t.Errorf("expected 'invalid regex' error, got: %v", err)
		}
	})

	t.Run("no matches returns message", func(t *testing.T) {
		dir := t.TempDir()
		os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hello\n"), 0o644)

		result, err := tool.Execute(map[string]any{
			"pattern": "zzzzz",
			"path":    dir,
		}, nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if result != "No matches found." {
			t.Errorf("expected no matches message, got: %s", result)
		}
	})

	t.Run("skips hidden directories", func(t *testing.T) {
		dir := t.TempDir()
		hiddenDir := filepath.Join(dir, ".hidden")
		os.MkdirAll(hiddenDir, 0o755)
		os.WriteFile(filepath.Join(hiddenDir, "secret.txt"), []byte("findme\n"), 0o644)
		os.WriteFile(filepath.Join(dir, "visible.txt"), []byte("findme\n"), 0o644)

		result, err := tool.Execute(map[string]any{
			"pattern": "findme",
			"path":    dir,
		}, nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if strings.Contains(result, ".hidden") {
			t.Errorf("should not search hidden dirs, got: %s", result)
		}
		if !strings.Contains(result, "visible.txt") {
			t.Errorf("should find visible.txt, got: %s", result)
		}
	})

	t.Run("context lines shows surrounding lines", func(t *testing.T) {
		dir := t.TempDir()
		content := "line1\nline2\nMATCH\nline4\nline5\n"
		os.WriteFile(filepath.Join(dir, "ctx.txt"), []byte(content), 0o644)

		result, err := tool.Execute(map[string]any{
			"pattern":       "MATCH",
			"path":          dir,
			"context_lines": float64(1),
		}, nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(result, "line2") {
			t.Errorf("expected context line before match, got: %s", result)
		}
		if !strings.Contains(result, "line4") {
			t.Errorf("expected context line after match, got: %s", result)
		}
		if !strings.Contains(result, "MATCH") {
			t.Errorf("expected match line, got: %s", result)
		}
	})
}
