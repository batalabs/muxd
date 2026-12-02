// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package roles

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/zalando/go-keyring"
)

// TestMain lets the test binary act as the BROWSER command, or report whether
// it was started with a console.
func TestMain(m *testing.M) {
	if out := os.Getenv("MUXD_TEST_CONSOLE_OUT"); out != "" {
		_ = os.WriteFile(out, []byte(strconv.FormatUint(uint64(consoleCodePage()), 10)), 0o600)
		os.Exit(0)
	}
	if out := os.Getenv("MUXD_TEST_BROWSER_OUT"); out != "" && len(os.Args) == 2 {
		_ = os.WriteFile(out, []byte(os.Args[1]), 0o600)
		os.Exit(0)
	}
	os.Exit(runIsolated(m))
}

// runIsolated points every user profile directory at a temporary one and
// replaces the OS keyring with an in-memory mock, so tests never read or
// change the developer's preferences, lockfiles or saved credentials.
func runIsolated(m *testing.M) int {
	home, err := os.MkdirTemp("", "muxd-roles-test-home-")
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

func TestOpenBrowserHonorsBrowserVariable(t *testing.T) {
	out := filepath.Join(t.TempDir(), "opened")
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("BROWSER", executable)
	t.Setenv("MUXD_TEST_BROWSER_OUT", out)
	if err := openBrowser("http://127.0.0.1:4097/local/dashboard"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if got, err := os.ReadFile(out); err == nil {
			if string(got) != "http://127.0.0.1:4097/local/dashboard" {
				t.Fatalf("BROWSER received %q", got)
			}
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("openBrowser did not run the BROWSER command")
}
