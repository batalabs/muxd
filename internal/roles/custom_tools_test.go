// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package roles

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/batalabs/muxd/internal/tools"
)

func TestLoadCustomTools_logsSkippedFiles(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "broken.json"), []byte("{oops"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ok_tool.json"), []byte(`{"name":"ok_tool","command":"echo ok"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var logged []string
	reg := tools.NewCustomToolRegistry()
	loadCustomTools(reg, dir, func(format string, args ...any) {
		logged = append(logged, fmt.Sprintf(format, args...))
	})
	if reg.Find("ok_tool") == nil {
		t.Error("valid custom tool was not loaded")
	}
	if len(logged) != 1 || !strings.Contains(logged[0], "broken.json") {
		t.Fatalf("logged %q, want one warning naming broken.json", logged)
	}
}
