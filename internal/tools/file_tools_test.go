// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFileReadTool(t *testing.T) {
	tool := fileReadTool()

	t.Run("reads file with line numbers", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "hello.txt")
		os.WriteFile(path, []byte("line1\nline2\nline3\n"), 0o644)

		result, err := tool.Execute(map[string]any{"path": path}, nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(result, "line1") {
			t.Errorf("expected line1 in result, got: %s", result)
		}
		if !strings.Contains(result, "1 │") {
			t.Errorf("expected line number prefix, got: %s", result)
		}
	})

	t.Run("offset and limit", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "nums.txt")
		os.WriteFile(path, []byte("a\nb\nc\nd\ne\n"), 0o644)

		result, err := tool.Execute(map[string]any{
			"path":   path,
			"offset": float64(2),
			"limit":  float64(2),
		}, nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(result, "b") {
			t.Errorf("expected line b (offset=2), got: %s", result)
		}
		if strings.Contains(result, "   1 │") {
			t.Errorf("should not contain line 1, got: %s", result)
		}
		// Should have exactly 2 non-empty output lines.
		lines := strings.Split(strings.TrimRight(result, "\n"), "\n")
		if len(lines) != 2 {
			t.Errorf("expected 2 lines, got %d: %v", len(lines), lines)
		}
	})

	t.Run("missing file returns error", func(t *testing.T) {
		_, err := tool.Execute(map[string]any{"path": "/nonexistent/file.txt"}, nil)
		if err == nil {
			t.Fatal("expected error for missing file")
		}
	})

	t.Run("empty path returns error", func(t *testing.T) {
		_, err := tool.Execute(map[string]any{"path": ""}, nil)
		if err == nil {
			t.Fatal("expected error for empty path")
		}
	})

	t.Run("truncates at 50KB", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "big.txt")
		// Create a file with enough content to exceed 50KB when line-numbered.
		bigContent := strings.Repeat("x"+strings.Repeat("y", 99)+"\n", 600)
		os.WriteFile(path, []byte(bigContent), 0o644)

		result, err := tool.Execute(map[string]any{"path": path}, nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(result, "truncated at 50KB") {
			t.Errorf("expected truncation message, got length %d", len(result))
		}
	})
}

func TestFileWriteTool(t *testing.T) {
	tool := fileWriteTool()

	t.Run("writes new file", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "out.txt")

		result, err := tool.Execute(map[string]any{
			"path":    path,
			"content": "hello world",
		}, nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(result, "Wrote") {
			t.Errorf("expected Wrote in result, got: %s", result)
		}
		data, _ := os.ReadFile(path)
		if string(data) != "hello world" {
			t.Errorf("file content mismatch: %s", data)
		}
	})

	t.Run("creates parent directories", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "sub", "deep", "file.txt")

		_, err := tool.Execute(map[string]any{
			"path":    path,
			"content": "nested",
		}, nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		data, _ := os.ReadFile(path)
		if string(data) != "nested" {
			t.Errorf("file content mismatch: %s", data)
		}
	})

	t.Run("overwrites existing file", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "overwrite.txt")
		os.WriteFile(path, []byte("old"), 0o644)

		_, err := tool.Execute(map[string]any{
			"path":    path,
			"content": "new",
		}, nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		data, _ := os.ReadFile(path)
		if string(data) != "new" {
			t.Errorf("expected 'new', got: %s", data)
		}
	})

	t.Run("writes empty content", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "empty.txt")

		result, err := tool.Execute(map[string]any{
			"path":    path,
			"content": "",
		}, nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(result, "0 bytes") {
			t.Errorf("expected 0 bytes in result, got: %s", result)
		}
	})
}

func TestFileEditTool(t *testing.T) {
	tool := fileEditTool()

	t.Run("single replacement", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "edit.txt")
		os.WriteFile(path, []byte("hello world"), 0o644)

		result, err := tool.Execute(map[string]any{
			"path":       path,
			"old_string": "world",
			"new_string": "earth",
		}, nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(result, "Edited") {
			t.Errorf("expected Edited in result, got: %s", result)
		}
		data, _ := os.ReadFile(path)
		if string(data) != "hello earth" {
			t.Errorf("expected 'hello earth', got: %s", data)
		}
	})

	t.Run("zero matches returns error", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "edit.txt")
		os.WriteFile(path, []byte("hello world"), 0o644)

		_, err := tool.Execute(map[string]any{
			"path":       path,
			"old_string": "missing",
			"new_string": "replacement",
		}, nil)
		if err == nil {
			t.Fatal("expected error for zero matches")
		}
		if !strings.Contains(err.Error(), "not found") {
			t.Errorf("expected 'not found' error, got: %v", err)
		}
	})

	t.Run("multiple matches without replace_all returns error", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "edit.txt")
		os.WriteFile(path, []byte("aaa bbb aaa"), 0o644)

		_, err := tool.Execute(map[string]any{
			"path":       path,
			"old_string": "aaa",
			"new_string": "ccc",
		}, nil)
		if err == nil {
			t.Fatal("expected error for multiple matches")
		}
		if !strings.Contains(err.Error(), "2 times") {
			t.Errorf("expected '2 times' error, got: %v", err)
		}
		if !strings.Contains(err.Error(), "replace_all") {
			t.Errorf("expected error to mention replace_all, got: %v", err)
		}
	})

	t.Run("replace_all replaces all occurrences", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "edit.txt")
		os.WriteFile(path, []byte("foo bar foo baz foo"), 0o644)

		result, err := tool.Execute(map[string]any{
			"path":        path,
			"old_string":  "foo",
			"new_string":  "qux",
			"replace_all": true,
		}, nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(result, "3 occurrence(s)") {
			t.Errorf("expected 3 occurrences, got: %s", result)
		}
		data, _ := os.ReadFile(path)
		if string(data) != "qux bar qux baz qux" {
			t.Errorf("expected all foo replaced, got: %s", data)
		}
	})

	t.Run("replace with empty new_string deletes text", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "edit.txt")
		os.WriteFile(path, []byte("remove this"), 0o644)

		_, err := tool.Execute(map[string]any{
			"path":       path,
			"old_string": " this",
			"new_string": "",
		}, nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		data, _ := os.ReadFile(path)
		if string(data) != "remove" {
			t.Errorf("expected 'remove', got: %s", data)
		}
	})
}

func TestIsDeniedConfigFile(t *testing.T) {
	origGetwd := Getwd
	t.Cleanup(func() { Getwd = origGetwd })

	dir := t.TempDir()
	Getwd = func() (string, error) { return dir, nil }

	t.Run("config.json in cwd is denied", func(t *testing.T) {
		path := filepath.Join(dir, "config.json")
		if !IsDeniedConfigFile(path, "") {
			t.Error("expected config.json in cwd to be denied")
		}
	})

	t.Run("random file not denied", func(t *testing.T) {
		path := filepath.Join(dir, "readme.md")
		if IsDeniedConfigFile(path, "") {
			t.Error("expected readme.md to not be denied")
		}
	})

	t.Run("file_read blocks config.json", func(t *testing.T) {
		path := filepath.Join(dir, "config.json")
		os.WriteFile(path, []byte(`{"key":"secret"}`), 0o644)
		tool := fileReadTool()
		_, err := tool.Execute(map[string]any{"path": path}, nil)
		if err == nil {
			t.Fatal("expected error when reading config.json")
		}
		if !strings.Contains(err.Error(), "access denied") {
			t.Errorf("expected 'access denied' error, got: %v", err)
		}
	})
}

func TestIsBinary(t *testing.T) {
	tests := []struct {
		name string
		data []byte
		want bool
	}{
		{
			name: "text returns false",
			data: []byte("hello world\nthis is text"),
			want: false,
		},
		{
			name: "null byte returns true",
			data: []byte("hello\x00world"),
			want: true,
		},
		{
			name: "empty returns false",
			data: []byte{},
			want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := IsBinary(tt.data)
			if got != tt.want {
				t.Errorf("IsBinary(%q) = %v, want %v", tt.data, got, tt.want)
			}
		})
	}
}

func TestWriteTools_rejectProtectedFiles(t *testing.T) {
	const secret = "sk-protected-secret"
	const line = `{"api_key":"` + secret + `"}`
	const original = line + "\n"
	tests := []struct {
		name  string
		tool  ToolDef
		input func(path string) map[string]any
	}{
		{"file_write", fileWriteTool(), func(path string) map[string]any {
			return map[string]any{"path": path, "content": "{}"}
		}},
		{"file_edit", fileEditTool(), func(path string) map[string]any {
			return map[string]any{"path": path, "old_string": "api_key", "new_string": "token"}
		}},
		{"patch_apply", patchApplyTool(), func(path string) map[string]any {
			return map[string]any{"patch": "--- a/" + path + "\n+++ b/" + path + "\n@@ -1,1 +1,1 @@\n-" + line + "\n+{}\n"}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			protected := t.TempDir()
			t.Setenv("CODEX_HOME", protected)
			path := filepath.Join(protected, "auth.json")
			if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
				t.Fatal(err)
			}

			result, err := tt.tool.Execute(tt.input(path), &ToolContext{Cwd: protected})
			if err == nil {
				t.Errorf("expected access denied, got result: %s", result)
			}
			if strings.Contains(result, secret) {
				t.Errorf("result leaked protected content: %s", result)
			}
			data, readErr := os.ReadFile(path)
			if readErr != nil || string(data) != original {
				t.Errorf("protected file was modified: %q (%v)", data, readErr)
			}
		})
	}
}
