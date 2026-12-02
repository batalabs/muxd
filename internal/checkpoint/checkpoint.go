// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package checkpoint

import (
	"bytes"
	"fmt"
	"os/exec"
	"strings"
)

// ---------------------------------------------------------------------------
// Git helpers (all exported)
// ---------------------------------------------------------------------------

// GitRun executes a git command and returns trimmed stdout.
// Stderr is captured separately so that warnings (e.g. CRLF on Windows)
// don't corrupt the stdout result.
func GitRun(args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	out := strings.TrimSpace(stdout.String())
	if err != nil {
		errMsg := strings.TrimSpace(stderr.String())
		if errMsg == "" {
			errMsg = out
		}
		return out, fmt.Errorf("git %s: %s: %w", args[0], errMsg, err)
	}
	return out, nil
}

// DetectGitRepo returns the repo root if the cwd is inside a git repo.
func DetectGitRepo() (string, bool) {
	return DetectGitRepoIn("")
}

// DetectGitRepoIn returns the repo root if dir is inside a git repo. An empty
// dir means the process's working directory.
func DetectGitRepoIn(dir string) (string, bool) {
	args := []string{"rev-parse", "--show-toplevel"}
	if dir != "" {
		args = append([]string{"-C", dir}, args...)
	}
	root, err := GitRun(args...)
	if err != nil {
		return "", false
	}
	return root, true
}
