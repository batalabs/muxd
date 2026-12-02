// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package checkpoint

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// initTestRepo creates an isolated git repo in a temp directory with an
// initial commit. It changes cwd to the repo dir and restores it on cleanup.
func initTestRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()

	origDir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chdir(origDir) })

	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}

	cmds := [][]string{
		{"git", "init"},
		{"git", "config", "user.email", "test@test.com"},
		{"git", "config", "user.name", "Test"},
		{"git", "commit", "--allow-empty", "-m", "initial"},
	}
	for _, args := range cmds {
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("setup %v failed: %s: %v", args, out, err)
		}
	}
	return dir
}

func TestGitRun(t *testing.T) {
	t.Run("returns trimmed stdout", func(t *testing.T) {
		initTestRepo(t)
		out, err := GitRun("rev-parse", "--is-inside-work-tree")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if out != "true" {
			t.Fatalf("expected 'true', got %q", out)
		}
	})

	t.Run("returns error for bad command", func(t *testing.T) {
		initTestRepo(t)
		_, err := GitRun("not-a-real-subcommand")
		if err == nil {
			t.Fatal("expected error for invalid git subcommand")
		}
	})

	t.Run("error includes subcommand name", func(t *testing.T) {
		initTestRepo(t)
		_, err := GitRun("not-a-real-subcommand")
		if err == nil {
			t.Fatal("expected error")
		}
		if !strings.Contains(err.Error(), "git not-a-real-subcommand") {
			t.Errorf("error should include subcommand, got: %v", err)
		}
	})
}

func TestDetectGitRepo(t *testing.T) {
	t.Run("inside repo returns true", func(t *testing.T) {
		dir := initTestRepo(t)
		// Resolve symlinks (macOS /tmp -> /private/var/...)
		dir, _ = filepath.EvalSymlinks(dir)
		root, ok := DetectGitRepo()
		if !ok {
			t.Fatal("expected git repo to be detected")
		}
		root, _ = filepath.EvalSymlinks(root)
		// Normalize paths for comparison (Windows may differ in case/separators).
		if filepath.Clean(root) != filepath.Clean(dir) {
			t.Fatalf("expected root %q, got %q", dir, root)
		}
	})

	t.Run("subdirectory returns true", func(t *testing.T) {
		dir := initTestRepo(t)
		sub := filepath.Join(dir, "subdir")
		if err := os.Mkdir(sub, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chdir(sub); err != nil {
			t.Fatal(err)
		}
		_, ok := DetectGitRepo()
		if !ok {
			t.Fatal("expected git repo to be detected from subdirectory")
		}
	})

	t.Run("outside repo returns false", func(t *testing.T) {
		dir := t.TempDir() // plain temp dir, no git init
		origDir, _ := os.Getwd()
		t.Cleanup(func() { os.Chdir(origDir) })
		if err := os.Chdir(dir); err != nil {
			t.Fatal(err)
		}
		_, ok := DetectGitRepo()
		if ok {
			t.Fatal("expected git repo NOT to be detected outside a repo")
		}
	})
}
