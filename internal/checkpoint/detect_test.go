// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package checkpoint

import (
	"os/exec"
	"path/filepath"
	"testing"
)

func TestDetectGitRepoIn(t *testing.T) {
	repo := t.TempDir()
	if out, err := exec.Command("git", "-C", repo, "init").CombinedOutput(); err != nil {
		t.Fatalf("git init: %s: %v", out, err)
	}
	plain := t.TempDir()
	tests := []struct {
		name   string
		dir    string
		wantOK bool
	}{
		{name: "repo directory is detected", dir: repo, wantOK: true},
		{name: "plain directory is not a repo", dir: plain, wantOK: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root, ok := DetectGitRepoIn(tc.dir)
			if ok != tc.wantOK {
				t.Fatalf("DetectGitRepoIn(%q) ok = %v, want %v", tc.dir, ok, tc.wantOK)
			}
			if !ok {
				return
			}
			want, _ := filepath.EvalSymlinks(repo)
			got, _ := filepath.EvalSymlinks(root)
			if filepath.Clean(got) != filepath.Clean(want) {
				t.Fatalf("root = %q, want %q", got, want)
			}
		})
	}
}
