// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package roles

import (
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

// detachLocal starts the background Hub and worker with a hidden console.
// DETACHED_PROCESS would leave it with no console at all, so every console
// program it runs later (git, language servers, tools) would open its own
// window. CREATE_NO_WINDOW gives it one invisible console that they share.
func detachLocal(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: windows.CREATE_NEW_PROCESS_GROUP | windows.CREATE_NO_WINDOW,
		HideWindow:    true,
	}
}
