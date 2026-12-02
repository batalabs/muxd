// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tools

import (
	"strings"
	"testing"

	"github.com/batalabs/muxd/internal/lsp"
)

// ---------------------------------------------------------------------------
// lsp tool (multi-language)
// ---------------------------------------------------------------------------

func TestLSPTool(t *testing.T) {
	tool := lspTool()

	if tool.Spec.Name != "lsp" {
		t.Errorf("got name %q, want 'lsp'", tool.Spec.Name)
	}

	// Check that language param exists
	if _, ok := tool.Spec.Properties["language"]; !ok {
		t.Error("lsp tool should have a 'language' property")
	}

	// Check that action enum includes all expected actions
	actionProp := tool.Spec.Properties["action"]
	expectedActions := []string{"definition", "references", "diagnostics", "hover", "implementation", "symbols", "workspace_symbol"}
	for _, a := range expectedActions {
		found := false
		for _, e := range actionProp.Enum {
			if e == a {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("action enum missing %q", a)
		}
	}
}

func TestLSPToolValidation(t *testing.T) {
	tool := lspTool()

	t.Run("missing action returns error", func(t *testing.T) {
		_, err := tool.Execute(map[string]any{}, &ToolContext{})
		if err == nil {
			t.Fatal("expected error for missing action")
		}
		if !strings.Contains(err.Error(), "action is required") {
			t.Errorf("expected 'action is required' error, got: %v", err)
		}
	})

	t.Run("unknown action returns error", func(t *testing.T) {
		_, err := tool.Execute(map[string]any{
			"action": "fly_to_moon",
			"file":   "test.go",
		}, &ToolContext{})
		if err == nil {
			t.Fatal("expected error for unknown action")
		}
		if !strings.Contains(err.Error(), "unknown action") {
			t.Errorf("expected 'unknown action' error, got: %v", err)
		}
	})

	t.Run("definition without file returns error", func(t *testing.T) {
		_, err := tool.Execute(map[string]any{
			"action": "definition",
			"line":   float64(10),
			"column": float64(5),
		}, &ToolContext{})
		if err == nil {
			t.Fatal("expected error for missing file")
		}
	})

	t.Run("definition without line/col returns error", func(t *testing.T) {
		_, err := tool.Execute(map[string]any{
			"action": "definition",
			"file":   "test.go",
		}, &ToolContext{})
		if err == nil {
			t.Fatal("expected error for missing line/col")
		}
	})

	t.Run("workspace_symbol without query returns error", func(t *testing.T) {
		_, err := tool.Execute(map[string]any{
			"action": "workspace_symbol",
		}, &ToolContext{})
		if err == nil {
			t.Fatal("expected error for missing query")
		}
	})

	t.Run("unknown language returns error", func(t *testing.T) {
		_, err := tool.Execute(map[string]any{
			"action":   "definition",
			"language": "brainfuck",
			"file":     "test.bf",
			"line":     float64(1),
			"column":   float64(1),
		}, &ToolContext{})
		if err == nil {
			t.Fatal("expected error for unknown language")
		}
		if !strings.Contains(err.Error(), "unknown language") {
			t.Errorf("expected 'unknown language' error, got: %v", err)
		}
	})
}

// ---------------------------------------------------------------------------
// go_lsp backward compat
// ---------------------------------------------------------------------------

func TestGoLSPToolBackwardCompat(t *testing.T) {
	tool := goLSPTool()

	if tool.Spec.Name != "go_lsp" {
		t.Errorf("got name %q, want 'go_lsp'", tool.Spec.Name)
	}

	// go_lsp should NOT have a language param (it's always go)
	if _, ok := tool.Spec.Properties["language"]; ok {
		t.Error("go_lsp tool should NOT have a 'language' property (it's always go)")
	}
}

// ---------------------------------------------------------------------------
// Output formatting
// ---------------------------------------------------------------------------

func TestFormatLocations(t *testing.T) {
	t.Run("empty", func(t *testing.T) {
		s := formatLocations("Definition", nil)
		if !strings.Contains(s, "No Definition found") {
			t.Errorf("expected empty message, got: %s", s)
		}
	})

	t.Run("with results", func(t *testing.T) {
		s := formatLocations("References", []lsp.Location{
			{File: "foo.go", Line: 10, Column: 5, EndLine: 10, EndColumn: 12},
		})
		if !strings.Contains(s, "1 result") {
			t.Errorf("expected result count, got: %s", s)
		}
		if !strings.Contains(s, "foo.go:10:5-10:12") {
			t.Errorf("expected formatted location, got: %s", s)
		}
	})
}

func TestFormatDiagnostics(t *testing.T) {
	t.Run("empty", func(t *testing.T) {
		s := formatDiagnostics(nil)
		if !strings.Contains(s, "clean") {
			t.Errorf("expected clean message, got: %s", s)
		}
	})
}

func TestFormatHover(t *testing.T) {
	t.Run("nil", func(t *testing.T) {
		s := formatHover(nil)
		if !strings.Contains(s, "No hover info") {
			t.Errorf("expected no hover message, got: %s", s)
		}
	})
}

func TestFormatSymbols(t *testing.T) {
	t.Run("empty", func(t *testing.T) {
		s := formatSymbols(nil)
		if !strings.Contains(s, "No symbols") {
			t.Errorf("expected no symbols message, got: %s", s)
		}
	})
}

func TestGetInt(t *testing.T) {
	tests := []struct {
		input map[string]any
		key   string
		want  int
	}{
		{map[string]any{"x": float64(42)}, "x", 42},
		{map[string]any{"x": 42}, "x", 42},
		{map[string]any{"x": "not a number"}, "x", 0},
		{map[string]any{}, "x", 0},
	}
	for _, tt := range tests {
		got := getInt(tt.input, tt.key)
		if got != tt.want {
			t.Errorf("getInt(%v, %q) = %d, want %d", tt.input, tt.key, got, tt.want)
		}
	}
}

// ---------------------------------------------------------------------------
// LSPStatus
// ---------------------------------------------------------------------------

func TestLSPStatus(t *testing.T) {
	t.Run("does not panic when manager is nil", func(t *testing.T) {
		// Temporarily reset lspManagerInst to nil to simulate no LSP ops yet.
		lspManagerMu.Lock()
		orig := lspManagerInst
		lspManagerInst = nil
		lspManagerMu.Unlock()
		defer func() {
			lspManagerMu.Lock()
			lspManagerInst = orig
			lspManagerMu.Unlock()
		}()

		result := LSPStatus()
		if result == "" {
			t.Error("LSPStatus returned empty string")
		}
	})

	t.Run("contains all registered languages", func(t *testing.T) {
		result := LSPStatus()
		for _, lang := range []string{"go", "python", "typescript", "c", "cpp"} {
			if !strings.Contains(result, lang) {
				t.Errorf("LSPStatus output missing language %q", lang)
			}
		}
	})

	t.Run("contains installed or not installed for each language", func(t *testing.T) {
		result := LSPStatus()
		if !strings.Contains(result, "installed") {
			t.Error("LSPStatus output should contain 'installed' or 'not installed'")
		}
	})
}
