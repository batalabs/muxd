// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tools

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/batalabs/muxd/internal/provider"
)

func bashTool() ToolDef {
	return ToolDef{
		Spec: provider.ToolSpec{
			Name:        "bash",
			Description: "Run a shell command and return stdout+stderr. Use for git, build commands, installers, and other CLI tools. Prefer file_read/file_edit/grep for file operations.",
			Properties: map[string]provider.ToolProp{
				"command": {Type: "string", Description: "Shell command to execute"},
				"timeout": {Type: "integer", Description: "Timeout in seconds (default: 30, max: 120)"},
			},
			Required: []string{"command"},
		},
		Execute: func(input map[string]any, ctx *ToolContext) (string, error) {
			command, ok := input["command"].(string)
			if !ok || command == "" {
				return "", fmt.Errorf("command is required")
			}

			timeout := 30
			if v, ok := input["timeout"].(float64); ok && v > 0 {
				timeout = max(1, int(min(v, 120)))
			}

			var parent context.Context
			if ctx != nil && ctx.Ctx != nil {
				parent = ctx.Ctx
			} else {
				parent = context.Background()
			}
			cmdCtx, cancel := context.WithTimeout(parent, time.Duration(timeout)*time.Second)
			defer cancel()

			var cmd *exec.Cmd
			if runtime.GOOS == "windows" {
				// Prefer a POSIX shell when command syntax requires it (e.g. heredocs).
				if needsPosixShell(command) {
					if _, err := exec.LookPath("bash"); err == nil {
						cmd = exec.CommandContext(cmdCtx, "bash", "-lc", command)
					} else if _, err := exec.LookPath("sh"); err == nil {
						cmd = exec.CommandContext(cmdCtx, "sh", "-c", command)
					}
				}
				if cmd == nil {
					cmd = exec.CommandContext(cmdCtx, "cmd", "/C", command)
				}
			} else {
				cmd = exec.CommandContext(cmdCtx, "sh", "-c", command)
			}
			cwd, _ := Getwd()
			if ctx != nil && ctx.Cwd != "" {
				cwd = ctx.Cwd
			}
			cmd.Dir = cwd
			sanitizeEnv(cmd)

			// Kill the entire process group so child processes don't
			// survive after cancellation.
			setProcGroup(cmd)

			// Redirect stdout/stderr to a temp file instead of pipes.
			// When output goes to an *os.File, Go passes the handle
			// directly to the child process without creating I/O-copying
			// goroutines. This means cmd.Wait() only blocks on process
			// exit — not on pipe reads — and is fully cancellable by
			// cmd.Cancel (taskkill on Windows, kill -PGID on Unix).
			// With pipes, child processes that inherit the pipe handles
			// (e.g. a launched browser) keep them open after the parent
			// exits, causing CombinedOutput to hang indefinitely.
			tmpFile, tmpErr := os.CreateTemp("", "muxd-bash-*.txt")
			if tmpErr != nil {
				return "", fmt.Errorf("creating temp file: %w", tmpErr)
			}
			tmpPath := tmpFile.Name()
			defer os.Remove(tmpPath)

			cmd.Stdout = tmpFile
			cmd.Stderr = tmpFile

			// WaitDelay as a safety net: if Cancel fails to kill the
			// process, Wait returns after this delay regardless.
			cmd.WaitDelay = bashWaitDelay

			err := cmd.Run()
			_, _ = tmpFile.Seek(0, io.SeekStart)
			out, _ := io.ReadAll(io.LimitReader(tmpFile, maxToolText+1))
			_ = tmpFile.Close()
			result := limitToolText(string(out))

			if err != nil {
				if cmdCtx.Err() == context.Canceled {
					return result + "\n(canceled)", nil
				}
				if cmdCtx.Err() == context.DeadlineExceeded {
					return result + "\n(command timed out after " + strconv.Itoa(timeout) + "s)", nil
				}
				return result + "\n(exit code: " + err.Error() + ")", nil
			}

			return result, nil
		},
	}
}

func needsPosixShell(command string) bool {
	// Minimal heuristic: heredoc syntax is unsupported in cmd.exe.
	return strings.Contains(command, "<<")
}
