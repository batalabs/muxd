// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

//go:build unix

package codex

import (
	"os/exec"
	"sync"
	"syscall"
)

func startProcessTree(cmd *exec.Cmd) (func(), error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	pid := cmd.Process.Pid
	stop := sync.OnceFunc(func() { _ = syscall.Kill(-pid, syscall.SIGKILL) })
	return stop, nil
}
