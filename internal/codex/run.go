// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

// Package codex runs the installed Codex CLI without managing its credentials.
package codex

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

const maxPrompt = 64 << 10

// Run executes a read-only Codex turn using the operator's existing client.
func Run(ctx context.Context, workspace, prompt string, out io.Writer) error {
	if strings.TrimSpace(prompt) == "" || len(prompt) > maxPrompt {
		return fmt.Errorf("the prompt must be nonempty and at most 64 KiB")
	}
	workspace, err := filepath.Abs(workspace)
	if err != nil {
		return fmt.Errorf("resolve workspace: %w", err)
	}
	info, err := os.Stat(workspace)
	if err != nil {
		return fmt.Errorf("open workspace: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("workspace must be a directory")
	}

	launcher, err := findLauncher()
	if err != nil {
		return err
	}
	versionCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	version := launcher.command("--version")
	if err := preflight(versionCtx, version); err != nil {
		return fmt.Errorf("check Codex CLI version: %w", err)
	}

	cmd := launcher.command("exec", "--json", "--sandbox", "read-only", "--ephemeral", "--skip-git-repo-check", "--cd", workspace, "-")
	cmd.Dir = workspace
	cmd.Stdin = strings.NewReader(prompt)
	return runCommand(ctx, cmd, out)
}

// Available reports whether the installed Codex CLI is visible to this process.
func Available() bool {
	_, err := findLauncher()
	return err == nil
}

type cliLauncher struct {
	binary string
	script string
}

func (l cliLauncher) command(args ...string) *exec.Cmd {
	if l.script != "" {
		args = append([]string{l.script}, args...)
	}
	return exec.Command(l.binary, args...)
}

func findLauncher() (cliLauncher, error) {
	name := "codex"
	if runtime.GOOS == "windows" {
		name = "codex.exe"
	}
	explicit := os.Getenv("MUXD_CODEX_BIN")
	if explicit != "" {
		if !filepath.IsAbs(explicit) || (runtime.GOOS == "windows" && !strings.EqualFold(filepath.Ext(explicit), ".exe")) {
			return cliLauncher{}, fmt.Errorf("MUXD_CODEX_BIN must be an absolute path to the Codex executable")
		}
		name = explicit
	}
	binary, err := exec.LookPath(name)
	if err == nil {
		return cliLauncher{binary: binary}, nil
	}
	if runtime.GOOS == "windows" && explicit == "" && errors.Is(err, exec.ErrNotFound) {
		if shim, shimErr := exec.LookPath("codex.cmd"); shimErr == nil {
			return npmCodexLauncher(filepath.Dir(shim))
		}
	}
	return cliLauncher{}, fmt.Errorf("find the installed Codex CLI: %w", err)
}

func npmCodexLauncher(directory string) (cliLauncher, error) {
	script := filepath.Join(directory, "node_modules", "@openai", "codex", "bin", "codex.js")
	if info, err := os.Stat(script); err != nil || !info.Mode().IsRegular() {
		return cliLauncher{}, fmt.Errorf("found codex.cmd but could not find its npm package at %s", script)
	}
	node, err := exec.LookPath(filepath.Join(directory, "node.exe"))
	if err != nil {
		node, err = exec.LookPath("node.exe")
	}
	if err != nil {
		return cliLauncher{}, fmt.Errorf("find Node.js for the installed Codex CLI: %w", err)
	}
	// Invoke the npm entry point directly so arguments never pass through cmd.exe.
	return cliLauncher{binary: node, script: script}, nil
}

func runCommand(ctx context.Context, cmd *exec.Cmd, out io.Writer) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	stop, err := supervise(ctx, cmd)
	if err != nil {
		return fmt.Errorf("start Codex CLI: %w", err)
	}
	defer stop()

	streamErr := readEvents(stdout, out)
	if streamErr != nil && !errors.Is(streamErr, errIncomplete) {
		stop()
	}
	exitErr := cmd.Wait()
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("the Codex run was interrupted: %w", err)
	}
	if exitErr != nil && (streamErr == nil || errors.Is(streamErr, errIncomplete)) {
		return fmt.Errorf("the Codex CLI ended unsuccessfully: %w", exitErr)
	}
	return streamErr
}

func preflight(ctx context.Context, cmd *exec.Cmd) error {
	stop, err := supervise(ctx, cmd)
	if err != nil {
		return err
	}
	defer stop()
	err = cmd.Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

func supervise(ctx context.Context, cmd *exec.Cmd) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	stop, err := startProcessTree(cmd)
	if err != nil {
		return nil, err
	}
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			stop()
		case <-done:
		}
	}()
	return sync.OnceFunc(func() {
		close(done)
		stop()
	}), nil
}

var errIncomplete = errors.New("the Codex event stream ended before the turn completed")

func readEvents(src io.Reader, out io.Writer) error {
	stream := bufio.NewScanner(src)
	stream.Buffer(make([]byte, 64<<10), 1<<20)
	total := 0
	complete := false
	for stream.Scan() {
		raw := stream.Bytes()
		total += len(raw) + 1
		if total > 32<<20 {
			return fmt.Errorf("the Codex event stream exceeded 32 MiB")
		}
		var event struct {
			Type    string
			Message string
			Error   struct{ Message string }
			Item    struct{ Type, Text string }
		}
		if err := json.Unmarshal(raw, &event); err != nil || event.Type == "" {
			return fmt.Errorf("invalid JSON event from Codex CLI")
		}
		switch event.Type {
		case "item.completed":
			if event.Item.Type == "agent_message" && event.Item.Text != "" {
				if _, err := fmt.Fprintln(out, terminalText(event.Item.Text)); err != nil {
					return err
				}
			}
		case "turn.completed":
			complete = true
		case "turn.failed", "error":
			message := strings.TrimSpace(event.Error.Message)
			if message == "" {
				message = strings.TrimSpace(event.Message)
			}
			if message == "" {
				return fmt.Errorf("the Codex CLI reported %s", event.Type)
			}
			return fmt.Errorf("the Codex CLI reported %s: %s", event.Type, terminalText(message))
		}
	}
	if err := stream.Err(); err != nil {
		return fmt.Errorf("read Codex event stream: %w", err)
	}
	if !complete {
		return errIncomplete
	}
	return nil
}

func terminalText(text string) string {
	return strings.Map(func(r rune) rune {
		if (r < 32 && r != '\n' && r != '\t') || (r >= 0x7f && r <= 0x9f) {
			return -1
		}
		return r
	}, text)
}
