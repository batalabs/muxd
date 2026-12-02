// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package daemon

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zalando/go-keyring"

	"github.com/batalabs/muxd/internal/config"
)

// TestMain points the home directory at a temporary one and mocks the OS
// keyring. Handlers under test save preferences, keys and lockfiles, and must
// never touch the developer's real config, credential store or a running
// worker's lockfile.
func TestMain(m *testing.M) {
	if os.Getenv(fakeMCPEnv) != "" { // started as a fake MCP server by mcp_trust_test.go
		os.Exit(runFakeMCPServer())
	}
	os.Exit(runIsolated(m))
}

func runIsolated(m *testing.M) int {
	home, err := os.MkdirTemp("", "muxd-daemon-test-home-")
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
	keyring.MockInit()
	return m.Run()
}

func TestUserDirsAreIsolated(t *testing.T) {
	tmp, err := filepath.EvalSymlinks(os.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dataDir, err := config.DataDir()
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		dir  string
	}{
		{"config dir", config.ConfigDir()},
		{"data dir", dataDir},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := filepath.EvalSymlinks(tc.dir)
			if err != nil {
				got = tc.dir
			}
			if !strings.HasPrefix(strings.ToLower(got), strings.ToLower(tmp)) {
				t.Fatalf("%s %q is outside the temp dir %q; tests would modify real user files", tc.name, got, tmp)
			}
		})
	}
}
