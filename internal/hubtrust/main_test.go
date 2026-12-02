// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hubtrust

import (
	"fmt"
	"os"
	"testing"
)

// TestMain points the profile directories at a temporary one so a test that
// uses the default pin file never touches the developer's config.
func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "muxd-hubtrust-test-home-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "creating test home:", err)
		os.Exit(1)
	}
	for _, key := range []string{"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA"} {
		_ = os.Setenv(key, home)
	}
	code := m.Run()
	_ = os.RemoveAll(home)
	os.Exit(code)
}
