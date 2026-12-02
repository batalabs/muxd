// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCustomToolRegistry_LoadFromDir_warnsAboutSkippedFiles(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"bad.json":      "{not valid json",
		"noname.json":   `{"command":"echo hi"}`,
		"builtin.json":  `{"name":"bash","command":"echo hi"}`,
		"notes.txt":     "ignored: not a tool file",
		"good_one.json": `{"name":"good_one","command":"echo ok"}`,
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	reg := NewCustomToolRegistry()
	warnings, err := reg.LoadFromDir(dir)
	if err != nil {
		t.Fatalf("LoadFromDir: %v", err)
	}
	if reg.Find("good_one") == nil {
		t.Error("valid tool was not registered")
	}
	joined := strings.Join(warnings, "\n")
	for _, name := range []string{"bad.json", "noname.json", "builtin.json"} {
		if !strings.Contains(joined, name) {
			t.Errorf("no warning names %s; warnings: %q", name, warnings)
		}
	}
	if strings.Contains(joined, "good_one.json") || strings.Contains(joined, "notes.txt") {
		t.Errorf("unexpected warning: %q", warnings)
	}
}
