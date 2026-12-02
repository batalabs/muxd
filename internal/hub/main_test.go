// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"fmt"
	"os"
	"testing"

	"github.com/zalando/go-keyring"
)

// TestMain points every user profile directory at a temporary one and mocks
// the OS keyring, so handlers under test never read or change the developer's
// preferences, lockfiles or saved credentials.
func TestMain(m *testing.M) {
	os.Exit(runIsolated(m))
}

func runIsolated(m *testing.M) int {
	home, err := os.MkdirTemp("", "muxd-hub-test-home-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "creating test home:", err)
		return 1
	}
	defer os.RemoveAll(home)
	for _, key := range []string{"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA"} {
		if err := os.Setenv(key, home); err != nil {
			fmt.Fprintf(os.Stderr, "setting %s: %v\n", key, err)
			return 1
		}
	}
	keyring.MockInit()
	return m.Run()
}
