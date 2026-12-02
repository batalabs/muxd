// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package roles

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

// consoleCodePage is zero when the process has no console attached.
func consoleCodePage() uint32 {
	cp, err := windows.GetConsoleCP()
	if err != nil {
		return 0
	}
	return cp
}

// A background Hub without a console makes every console program it runs open
// its own window, so detachLocal must keep a (hidden) console attached.
func TestDetachLocal_keepsHiddenConsole(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "console")
	cmd := exec.Command(executable)
	cmd.Env = append(os.Environ(), "MUXD_TEST_CONSOLE_OUT="+out)
	detachLocal(cmd)
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) == "0" {
		t.Fatal("detached process has no console; its child programs would each open a window")
	}
}
