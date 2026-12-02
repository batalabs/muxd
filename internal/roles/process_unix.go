// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

//go:build !windows

package roles

import (
	"os/exec"
	"syscall"
)

func detachLocal(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}
