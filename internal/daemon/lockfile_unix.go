// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

//go:build !windows

package daemon

import (
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// IsProcessAlive checks whether a process with the given PID is running.
func IsProcessAlive(pid int) bool {
	p, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	return p.Signal(syscall.Signal(0)) == nil
}

// tryLockFile takes an exclusive lock on file without waiting. flock locks
// belong to the open file description, so a second open cannot take it.
func tryLockFile(file *os.File) error {
	return unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB)
}
