// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package codex

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAvailableFindsWindowsNpmCodex(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "node_modules", "@openai", "codex", "bin", "codex.js")
	if err := os.MkdirAll(filepath.Dir(script), 0700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{filepath.Join(dir, "codex.cmd"), filepath.Join(dir, "node.exe"), script} {
		if err := os.WriteFile(path, nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
	t.Setenv("MUXD_CODEX_BIN", "")
	if !Available() {
		t.Fatal("could not find Codex installed through npm")
	}
}
