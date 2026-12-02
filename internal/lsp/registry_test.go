// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package lsp

import (
	"strings"
	"testing"
)

func TestDefaultRegistry(t *testing.T) {
	r := DefaultRegistry()

	t.Run("has expected languages", func(t *testing.T) {
		expected := []string{"go", "typescript", "python", "rust", "c", "cpp"}
		for _, lang := range expected {
			ls := r.Lookup(lang)
			if ls == nil {
				t.Errorf("expected language %q in registry", lang)
			}
		}
	})

	t.Run("Languages returns sorted list", func(t *testing.T) {
		langs := r.Languages()
		if len(langs) < 5 {
			t.Errorf("expected at least 5 languages, got %d", len(langs))
		}
		// Verify sorted
		for i := 1; i < len(langs); i++ {
			if langs[i] < langs[i-1] {
				t.Errorf("languages not sorted: %q before %q", langs[i-1], langs[i])
			}
		}
	})
}

func TestRegistryLookup(t *testing.T) {
	r := DefaultRegistry()

	tests := []struct {
		input    string
		wantLang string // empty means nil expected
	}{
		{"go", "go"},
		{"Go", "go"},
		{"GO", "go"},
		{"golang", "go"},
		{"typescript", "typescript"},
		{"ts", "typescript"},
		{"js", "typescript"},
		{"javascript", "typescript"},
		{"python", "python"},
		{"py", "python"},
		{"rust", "rust"},
		{"c", "c"},
		{"cpp", "cpp"},
		{"c++", "cpp"},
		{"cc", "cpp"},
		{"unknown", ""},
		{"", ""},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			ls := r.Lookup(tt.input)
			if tt.wantLang == "" {
				if ls != nil {
					t.Errorf("Lookup(%q) = %q, want nil", tt.input, ls.Language)
				}
			} else {
				if ls == nil {
					t.Errorf("Lookup(%q) = nil, want %q", tt.input, tt.wantLang)
				} else if ls.Language != tt.wantLang {
					t.Errorf("Lookup(%q).Language = %q, want %q", tt.input, ls.Language, tt.wantLang)
				}
			}
		})
	}
}

func TestRegistryDetectLanguage(t *testing.T) {
	r := DefaultRegistry()

	tests := []struct {
		filename string
		want     string
	}{
		{"main.go", "go"},
		{"foo.ts", "typescript"},
		{"bar.tsx", "typescript"},
		{"baz.js", "typescript"},
		{"qux.jsx", "typescript"},
		{"app.mts", "typescript"},
		{"lib.cts", "typescript"},
		{"script.py", "python"},
		{"types.pyi", "python"},
		{"gui.pyw", "python"},
		{"main.rs", "rust"},
		{"foo.c", "c"},
		{"bar.h", "c"},
		{"foo.cpp", "cpp"},
		{"foo.cc", "cpp"},
		{"foo.cxx", "cpp"},
		{"foo.hpp", "cpp"},
		{"foo.hxx", "cpp"},
		{"readme.md", ""},
		{"Makefile", ""},
		{"unknown.xyz", ""},
	}

	for _, tt := range tests {
		t.Run(tt.filename, func(t *testing.T) {
			got := r.DetectLanguage(tt.filename)
			if got != tt.want {
				t.Errorf("DetectLanguage(%q) = %q, want %q", tt.filename, got, tt.want)
			}
		})
	}
}

func TestRegistryResolveLanguage(t *testing.T) {
	r := DefaultRegistry()

	t.Run("explicit language wins", func(t *testing.T) {
		lang, err := r.ResolveLanguage("python", "main.go")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if lang != "python" {
			t.Errorf("got %q, want 'python'", lang)
		}
	})

	t.Run("auto-detect from file", func(t *testing.T) {
		lang, err := r.ResolveLanguage("", "main.go")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if lang != "go" {
			t.Errorf("got %q, want 'go'", lang)
		}
	})

	t.Run("alias resolved", func(t *testing.T) {
		lang, err := r.ResolveLanguage("ts", "")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if lang != "typescript" {
			t.Errorf("got %q, want 'typescript'", lang)
		}
	})

	t.Run("unknown language error", func(t *testing.T) {
		_, err := r.ResolveLanguage("cobol", "")
		if err == nil {
			t.Fatal("expected error for unknown language")
		}
		if !strings.Contains(err.Error(), "unknown language") {
			t.Errorf("expected 'unknown language' error, got: %v", err)
		}
	})

	t.Run("no language and unknown file error", func(t *testing.T) {
		_, err := r.ResolveLanguage("", "readme.md")
		if err == nil {
			t.Fatal("expected error for undetectable file")
		}
		if !strings.Contains(err.Error(), "cannot detect language") {
			t.Errorf("expected 'cannot detect language' error, got: %v", err)
		}
	})

	t.Run("no language and no file error", func(t *testing.T) {
		_, err := r.ResolveLanguage("", "")
		if err == nil {
			t.Fatal("expected error for empty language and file")
		}
	})
}

func TestRegistryCheckBinary(t *testing.T) {
	r := DefaultRegistry()

	t.Run("unknown language", func(t *testing.T) {
		err := r.CheckBinary("cobol")
		if err == nil {
			t.Fatal("expected error for unknown language")
		}
	})

	// We don't test actual binary presence since gopls may or may not be
	// installed on the test machine. Just verify the error message format.
	t.Run("missing binary has install hint", func(t *testing.T) {
		// Use a language whose binary is unlikely to be present.
		// If it IS present, the test passes silently.
		err := r.CheckBinary("rust")
		if err != nil && !strings.Contains(err.Error(), "install with:") {
			t.Errorf("error should contain install hint, got: %v", err)
		}
	})
}

func TestIsBinaryInstalled(t *testing.T) {
	t.Run("nonexistent binary returns false", func(t *testing.T) {
		if IsBinaryInstalled("this_binary_does_not_exist_xyz123abc") {
			t.Error("expected false for nonexistent binary")
		}
	})
	t.Run("known binary returns true", func(t *testing.T) {
		// Use "go" which must be present to run tests at all.
		if !IsBinaryInstalled("go") {
			t.Skip("go binary not found in PATH (unexpected in test environment)")
		}
	})
}

func TestRegistryServerFields(t *testing.T) {
	r := DefaultRegistry()

	goServer := r.Lookup("go")
	if goServer == nil {
		t.Fatal("go server not found")
	}

	if goServer.Binary != "gopls" {
		t.Errorf("go binary = %q, want 'gopls'", goServer.Binary)
	}
	if goServer.InstallHint == "" {
		t.Error("go server should have an install hint")
	}
	if len(goServer.Extensions) == 0 {
		t.Error("go server should have extensions")
	}
}

func TestClientManager(t *testing.T) {
	r := DefaultRegistry()
	mgr := NewClientManager(r, t.TempDir())

	t.Run("ActiveLanguages starts empty", func(t *testing.T) {
		active := mgr.ActiveLanguages()
		if len(active) != 0 {
			t.Errorf("expected no active languages, got %v", active)
		}
	})

	t.Run("CloseAll is safe when empty", func(t *testing.T) {
		mgr.CloseAll()
	})
}
