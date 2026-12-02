// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package projectrules

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoad(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte("Use Go 1.25."), 0o644); err != nil {
		t.Fatal(err)
	}
	got := Load(dir)
	if got == "" || !strings.Contains(got, "Go 1.25") {
		t.Fatalf("Load() = %q", got)
	}
}
