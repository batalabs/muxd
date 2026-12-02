// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

//go:build windows

package daemon

import (
	"os"

	"golang.org/x/sys/windows"
)

const processQueryLimitedInformation = 0x1000

// IsProcessAlive checks whether a process with the given PID is running.
func IsProcessAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	h, err := windows.OpenProcess(processQueryLimitedInformation, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	var exitCode uint32
	const stillActive = 259
	return windows.GetExitCodeProcess(h, &exitCode) == nil && exitCode == stillActive
}

// tryLockFile takes an exclusive lock on file without waiting. Windows locks
// belong to the handle, so a second open of the same file cannot take it.
func tryLockFile(file *os.File) error {
	return windows.LockFileEx(windows.Handle(file.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &windows.Overlapped{})
}
