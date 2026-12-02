// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tools

import (
	"fmt"
	"os"
	"testing"
)

// TestMain points the user profile at a temporary directory so tools that
// save memory, config or schedules never touch the developer's real files.
func TestMain(m *testing.M) {
	os.Exit(runIsolated(m))
}

func runIsolated(m *testing.M) int {
	home, err := os.MkdirTemp("", "muxd-tools-test-home-")
	if err != nil {
		fmt.Fprintf(os.Stderr, "creating test home: %v\n", err)
		return 1
	}
	defer os.RemoveAll(home)
	for _, key := range []string{"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA"} {
		if err := os.Setenv(key, home); err != nil {
			fmt.Fprintf(os.Stderr, "setting %s: %v\n", key, err)
			return 1
		}
	}
	return m.Run()
}
