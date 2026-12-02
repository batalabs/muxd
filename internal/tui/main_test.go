// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zalando/go-keyring"

	"github.com/batalabs/muxd/internal/config"
)

// TestMain points the home directories at a temporary one. Models under test
// write a runtime log and may save preferences, and must never touch the
// developer's real muxd profile.
func TestMain(m *testing.M) {
	os.Exit(runIsolated(m))
}

func runIsolated(m *testing.M) int {
	home, err := os.MkdirTemp("", "muxd-tui-test-home-")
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
	// Switching saved models reads API keys from the credential store.
	keyring.MockInit()
	return m.Run()
}

func TestRuntimeLogIsIsolated(t *testing.T) {
	dir, err := config.DataDir()
	if err != nil {
		t.Fatal(err)
	}
	tmp, err := filepath.EvalSymlinks(os.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := filepath.EvalSymlinks(filepath.Dir(filepath.Dir(filepath.Dir(dir))))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(strings.ToLower(resolved), strings.ToLower(tmp)) {
		t.Fatalf("data dir %q is outside the temp dir %q", dir, tmp)
	}
}
