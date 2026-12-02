// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tools

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// symlinkOrSkip creates a symlink, skipping the test where the OS refuses
// (Windows without Developer Mode or the symlink privilege).
func symlinkOrSkip(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
}

func TestResolveWithin(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name    string
		path    string
		want    string // relative to the resolved root
		outside bool
	}{
		{name: "dot is the root", path: ".", want: "."},
		{name: "empty is the root", path: "", want: "."},
		{name: "relative file", path: "sub/a.txt", want: filepath.Join("sub", "a.txt")},
		{name: "missing nested dirs", path: "new/deeper/b.txt", want: filepath.Join("new", "deeper", "b.txt")},
		{name: "absolute path inside", path: filepath.Join(root, "sub"), want: "sub"},
		{name: "dot-dot escape", path: "../x.txt", outside: true},
		{name: "dot-dot through a subdir", path: "sub/../../x.txt", outside: true},
		{name: "absolute path outside", path: filepath.Join(outside, "x.txt"), outside: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ResolveWithin(root, tc.path)
			if tc.outside {
				if !errors.Is(err, ErrOutsideRoot) {
					t.Fatalf("ResolveWithin(%q) = %q, %v; want ErrOutsideRoot", tc.path, got, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("ResolveWithin(%q): %v", tc.path, err)
			}
			if want := filepath.Join(realRoot, tc.want); !strings.EqualFold(got, want) {
				t.Errorf("ResolveWithin(%q) = %q, want %q", tc.path, got, want)
			}
		})
	}
}

func TestResolveWithin_symlinks(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	symlinkOrSkip(t, outside, filepath.Join(root, "linkdir"))
	symlinkOrSkip(t, filepath.Join(outside, "new.txt"), filepath.Join(root, "dangling.txt"))
	if err := os.MkdirAll(filepath.Join(root, "inner"), 0o755); err != nil {
		t.Fatal(err)
	}
	symlinkOrSkip(t, filepath.Join(root, "inner"), filepath.Join(root, "innerlink"))

	tests := []struct {
		name    string
		path    string
		outside bool
	}{
		{name: "directory link leaving the root", path: "linkdir/x.txt", outside: true},
		{name: "directory link itself", path: "linkdir", outside: true},
		{name: "dangling file link leaving the root", path: "dangling.txt", outside: true},
		{name: "link that stays inside", path: "innerlink/x.txt"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ResolveWithin(root, tc.path)
			if tc.outside != errors.Is(err, ErrOutsideRoot) {
				t.Fatalf("ResolveWithin(%q) = %q, %v; outside=%v", tc.path, got, err, tc.outside)
			}
			if !tc.outside && err != nil {
				t.Fatalf("ResolveWithin(%q): %v", tc.path, err)
			}
		})
	}
}

func TestPatchApply_rejectsSymlinkEscape(t *testing.T) {
	tests := []struct {
		name   string
		target string // patch target inside the workspace
		link   func(root, outside string) (target, link string)
	}{
		{
			name:   "through a directory link",
			target: "linkdir/victim.txt",
			link: func(root, outside string) (string, string) {
				return outside, filepath.Join(root, "linkdir")
			},
		},
		{
			name:   "through a file link",
			target: "evil.txt",
			link: func(root, outside string) (string, string) {
				return filepath.Join(outside, "victim.txt"), filepath.Join(root, "evil.txt")
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root, outside := t.TempDir(), t.TempDir()
			victim := filepath.Join(outside, "victim.txt")
			if err := os.WriteFile(victim, []byte("orig\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			target, link := tc.link(root, outside)
			symlinkOrSkip(t, target, link)
			patch := "--- a/" + tc.target + "\n+++ b/" + tc.target + "\n@@ -1,1 +1,1 @@\n-orig\n+pwned\n"
			_, err := patchApplyTool().Execute(map[string]any{"patch": patch}, &ToolContext{Cwd: root})
			if err == nil || !strings.Contains(err.Error(), "escapes the workspace") {
				t.Fatalf("expected workspace-escape error, got %v", err)
			}
			if data, _ := os.ReadFile(victim); string(data) != "orig\n" {
				t.Fatalf("patch modified a file outside the workspace: %q", data)
			}
		})
	}
}

func TestDeniedConfigFile_usesToolCwd(t *testing.T) {
	origGetwd := Getwd
	t.Cleanup(func() { Getwd = origGetwd })
	processCwd := t.TempDir()
	Getwd = func() (string, error) { return processCwd, nil }

	const secret = `{"api_key":"sk-tool-cwd-secret"}`
	tests := []struct {
		name  string
		tool  ToolDef
		input map[string]any
	}{
		{"file_read", fileReadTool(), map[string]any{"path": "config.json"}},
		{"file_write", fileWriteTool(), map[string]any{"path": "config.json", "content": "{}"}},
		{"file_edit", fileEditTool(), map[string]any{"path": "config.json", "old_string": "api_key", "new_string": "x"}},
		{"patch_apply", patchApplyTool(), map[string]any{"patch": "--- a/config.json\n+++ b/config.json\n@@ -1,1 +1,1 @@\n-" + secret + "\n+{}\n"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			workspace := t.TempDir()
			path := filepath.Join(workspace, "config.json")
			if err := os.WriteFile(path, []byte(secret+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			result, err := tc.tool.Execute(tc.input, &ToolContext{Cwd: workspace})
			if err == nil || !strings.Contains(err.Error(), "access denied") {
				t.Fatalf("expected access denied, got result %q, err %v", result, err)
			}
			if data, _ := os.ReadFile(path); string(data) != secret+"\n" {
				t.Errorf("config.json was modified: %q", data)
			}
		})
	}
}

func TestWriteTools_rejectDanglingLinkIntoProtectedStorage(t *testing.T) {
	tests := []struct {
		name  string
		tool  ToolDef
		input map[string]any
	}{
		{"file_write", fileWriteTool(), map[string]any{"path": "evil.json", "content": "planted"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			protected, workspace := t.TempDir(), t.TempDir()
			t.Setenv("CODEX_HOME", protected)
			planted := filepath.Join(protected, "auth.json")
			symlinkOrSkip(t, planted, filepath.Join(workspace, "evil.json"))
			if _, err := tc.tool.Execute(tc.input, &ToolContext{Cwd: workspace}); err == nil {
				t.Fatal("expected access denied for a link into protected storage")
			}
			if _, err := os.Stat(planted); !os.IsNotExist(err) {
				t.Fatalf("write followed the link into protected storage (stat err=%v)", err)
			}
		})
	}
}
