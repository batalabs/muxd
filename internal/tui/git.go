// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"fmt"
	"os/exec"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/batalabs/muxd/internal/daemon"
)

// CheckGitRepo detects whether the cwd is inside a git repo at startup.
func CheckGitRepo() tea.Cmd {
	return func() tea.Msg {
		root, ok := DetectGitRepo()
		return GitAvailableMsg{Available: ok, RepoRoot: root}
	}
}

// DetectGitRepo returns the repo root if the cwd is inside a git repo.
func DetectGitRepo() (string, bool) {
	root, err := GitRun("rev-parse", "--show-toplevel")
	if err != nil {
		return "", false
	}
	return root, true
}

// GitRun executes a git command and returns trimmed stdout.
func GitRun(args ...string) (string, error) {
	return gitRun(args...)
}

func gitRun(args ...string) (string, error) {
	c := exec.Command("git", args...)
	out, err := c.CombinedOutput()
	if err != nil {
		return strings.TrimSpace(string(out)), fmt.Errorf("git %s: %s: %w", args[0], strings.TrimSpace(string(out)), err)
	}
	return strings.TrimSpace(string(out)), nil
}

func restoreWorktreeCmd(d *daemon.DaemonClient, sessionID string, redo bool) tea.Cmd {
	return func() tea.Msg {
		turn, err := d.RestoreWorktree(sessionID, redo)
		if redo {
			return RedoDoneMsg{RestoredTurn: turn, Err: err}
		}
		return UndoDoneMsg{RestoredTurn: turn, Err: err}
	}
}
