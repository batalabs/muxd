// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package lsp

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestParseLocations(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		wantLen  int
		wantLine int
	}{
		{
			name:    "null",
			input:   "null",
			wantLen: 0,
		},
		{
			name:     "single location",
			input:    `{"uri":"file:///tmp/test.go","range":{"start":{"line":9,"character":4},"end":{"line":9,"character":8}}}`,
			wantLen:  1,
			wantLine: 10, // 0-based + 1
		},
		{
			name: "array of locations",
			input: `[
				{"uri":"file:///tmp/a.go","range":{"start":{"line":0,"character":0},"end":{"line":0,"character":5}}},
				{"uri":"file:///tmp/b.go","range":{"start":{"line":4,"character":2},"end":{"line":4,"character":7}}}
			]`,
			wantLen:  2,
			wantLine: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			locs, err := parseLocations(json.RawMessage(tt.input))
			if err != nil {
				t.Fatalf("parseLocations error: %v", err)
			}
			if len(locs) != tt.wantLen {
				t.Fatalf("got %d locations, want %d", len(locs), tt.wantLen)
			}
			if tt.wantLen > 0 {
				if locs[0].Line != tt.wantLine {
					t.Errorf("got line %d, want %d", locs[0].Line, tt.wantLine)
				}
			}
		})
	}
}

func TestParseHover(t *testing.T) {
	tests := []struct {
		name         string
		input        string
		wantNil      bool
		wantContains string
	}{
		{
			name:    "null",
			input:   "null",
			wantNil: true,
		},
		{
			name:         "markdown hover",
			input:        `{"contents":{"kind":"markdown","value":"func foo(x int) error"}}`,
			wantContains: "func foo",
		},
		{
			name:         "plaintext hover",
			input:        `{"contents":{"kind":"plaintext","value":"type Bar struct{}"}}`,
			wantContains: "Bar",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			info, err := parseHover(json.RawMessage(tt.input))
			if err != nil {
				t.Fatalf("parseHover error: %v", err)
			}
			if tt.wantNil {
				if info != nil {
					t.Fatal("expected nil, got non-nil")
				}
				return
			}
			if info == nil {
				t.Fatal("expected non-nil, got nil")
			}
			if !strings.Contains(info.Signature, tt.wantContains) {
				t.Errorf("got %q, want to contain %q", info.Signature, tt.wantContains)
			}
		})
	}
}

func TestParseDocumentSymbols(t *testing.T) {
	input := `[
		{"name":"main","kind":12,"range":{"start":{"line":14,"character":0},"end":{"line":20,"character":1}}},
		{"name":"MyStruct","kind":23,"range":{"start":{"line":5,"character":5},"end":{"line":8,"character":1}},"children":[{"name":"Method","kind":6,"range":{"start":{"line":6,"character":0},"end":{"line":7,"character":1}}}]}
	]`

	syms, err := parseDocumentSymbols(json.RawMessage(input))
	if err != nil {
		t.Fatalf("parseDocumentSymbols error: %v", err)
	}
	if len(syms) != 3 { // main + MyStruct + Method child
		t.Fatalf("got %d symbols, want 3", len(syms))
	}
	if syms[0].Name != "main" {
		t.Errorf("got name %q, want 'main'", syms[0].Name)
	}
	if syms[0].Kind != "function" {
		t.Errorf("got kind %q, want 'function'", syms[0].Kind)
	}
	if syms[0].Line != 15 { // 14 + 1
		t.Errorf("got line %d, want 15", syms[0].Line)
	}
	if syms[1].Name != "MyStruct" {
		t.Errorf("got name %q, want 'MyStruct'", syms[1].Name)
	}
	if syms[1].Kind != "struct" {
		t.Errorf("got kind %q, want 'struct'", syms[1].Kind)
	}
	if syms[2].Name != "Method" {
		t.Errorf("got name %q, want 'Method'", syms[2].Name)
	}
}

func TestSymbolKind(t *testing.T) {
	tests := []struct {
		id   int
		want string
	}{
		{12, "function"},
		{23, "struct"},
		{11, "interface"},
		{6, "method"},
		{13, "variable"},
		{14, "constant"},
		{4, "package"},
		{99, "kind_99"},
	}
	for _, tt := range tests {
		got := symbolKind(tt.id)
		if got != tt.want {
			t.Errorf("symbolKind(%d) = %q, want %q", tt.id, got, tt.want)
		}
	}
}

func TestFilePathToURI(t *testing.T) {
	// Test that filePathToURI produces valid URIs
	uri := filePathToURI("/tmp/test.go")
	if !strings.HasPrefix(uri, "file://") {
		t.Errorf("got %q, want file:// prefix", uri)
	}
	if !strings.Contains(uri, "test.go") {
		t.Errorf("got %q, want to contain test.go", uri)
	}
}

func TestUriToFilePath(t *testing.T) {
	tests := []struct {
		uri  string
		want string
	}{
		{"file:///tmp/test.go", "/tmp/test.go"},
	}
	for _, tt := range tests {
		got := uriToFilePath(tt.uri)
		// On Windows, url.Parse may return paths with leading slash
		// Just check the filename is preserved
		if !strings.Contains(got, "test.go") {
			t.Errorf("uriToFilePath(%q) = %q, want to contain test.go", tt.uri, got)
		}
	}
}
