// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestListFilesTool(t *testing.T) {
	tool := listFilesTool()

	t.Run("flat listing", func(t *testing.T) {
		dir := t.TempDir()
		os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a"), 0o644)
		os.WriteFile(filepath.Join(dir, "b.go"), []byte("b"), 0o644)
		os.MkdirAll(filepath.Join(dir, "sub"), 0o755)

		result, err := tool.Execute(map[string]any{"path": dir}, nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(result, "a.txt") {
			t.Errorf("expected a.txt, got: %s", result)
		}
		if !strings.Contains(result, "b.go") {
			t.Errorf("expected b.go, got: %s", result)
		}
		if !strings.Contains(result, "sub/") {
			t.Errorf("expected sub/ directory marker, got: %s", result)
		}
	})

	t.Run("recursive listing", func(t *testing.T) {
		dir := t.TempDir()
		os.MkdirAll(filepath.Join(dir, "sub"), 0o755)
		os.WriteFile(filepath.Join(dir, "top.txt"), []byte("t"), 0o644)
		os.WriteFile(filepath.Join(dir, "sub", "deep.txt"), []byte("d"), 0o644)

		result, err := tool.Execute(map[string]any{
			"path":      dir,
			"recursive": true,
		}, nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(result, "sub/deep.txt") {
			t.Errorf("expected sub/deep.txt, got: %s", result)
		}
		if !strings.Contains(result, "top.txt") {
			t.Errorf("expected top.txt, got: %s", result)
		}
	})

	t.Run("include filter", func(t *testing.T) {
		dir := t.TempDir()
		os.WriteFile(filepath.Join(dir, "a.go"), []byte("g"), 0o644)
		os.WriteFile(filepath.Join(dir, "b.txt"), []byte("t"), 0o644)

		result, err := tool.Execute(map[string]any{
			"path":    dir,
			"include": "*.go",
		}, nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(result, "a.go") {
			t.Errorf("expected a.go, got: %s", result)
		}
		if strings.Contains(result, "b.txt") {
			t.Errorf("should not contain b.txt, got: %s", result)
		}
	})

	t.Run("skips hidden directories", func(t *testing.T) {
		dir := t.TempDir()
		os.MkdirAll(filepath.Join(dir, ".git"), 0o755)
		os.WriteFile(filepath.Join(dir, ".git", "config"), []byte("c"), 0o644)
		os.WriteFile(filepath.Join(dir, "visible.txt"), []byte("v"), 0o644)

		result, err := tool.Execute(map[string]any{
			"path":      dir,
			"recursive": true,
		}, nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if strings.Contains(result, ".git") {
			t.Errorf("should not list .git contents, got: %s", result)
		}
		if !strings.Contains(result, "visible.txt") {
			t.Errorf("expected visible.txt, got: %s", result)
		}
	})

	t.Run("entry limit", func(t *testing.T) {
		dir := t.TempDir()
		// Create enough files to potentially trigger truncation message format.
		for i := 0; i < 10; i++ {
			os.WriteFile(filepath.Join(dir, filepath.Base(t.TempDir())+".txt"), []byte("x"), 0o644)
		}

		result, err := tool.Execute(map[string]any{"path": dir}, nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if result == "No entries found." {
			t.Error("expected some entries")
		}
	})

	t.Run("nonexistent path returns error", func(t *testing.T) {
		_, err := tool.Execute(map[string]any{"path": "/nonexistent/dir"}, nil)
		if err == nil {
			t.Fatal("expected error for nonexistent path")
		}
	})
}

func TestListFilesGlob(t *testing.T) {
	tool := listFilesTool()

	t.Run("glob pattern matches files", func(t *testing.T) {
		dir := t.TempDir()
		os.WriteFile(filepath.Join(dir, "a.go"), []byte("a"), 0o644)
		os.WriteFile(filepath.Join(dir, "b.go"), []byte("b"), 0o644)
		os.WriteFile(filepath.Join(dir, "c.txt"), []byte("c"), 0o644)

		result, err := tool.Execute(map[string]any{
			"path": filepath.Join(dir, "*.go"),
		}, nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(result, "a.go") {
			t.Errorf("expected a.go in results, got: %s", result)
		}
		if !strings.Contains(result, "b.go") {
			t.Errorf("expected b.go in results, got: %s", result)
		}
		if strings.Contains(result, "c.txt") {
			t.Errorf("should not contain c.txt, got: %s", result)
		}
	})

	t.Run("glob with no matches", func(t *testing.T) {
		dir := t.TempDir()
		result, err := tool.Execute(map[string]any{
			"path": filepath.Join(dir, "*.xyz"),
		}, nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if result != "No entries found." {
			t.Errorf("expected no entries message, got: %s", result)
		}
	})
}
