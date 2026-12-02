// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"testing"
)

func TestMaskSecret(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"", ""},
		{"ab", "****"},
		{"abcd", "****"},
		{"abcde", "****bcde"},
		{"xoxb-1234567890-abcdef", "****cdef"},
	}
	for _, tt := range tests {
		got := maskSecret(tt.input)
		if got != tt.want {
			t.Errorf("maskSecret(%q) = %q, want %q", tt.input, got, tt.want)
		}
	}
}

func TestIsMasked(t *testing.T) {
	if !isMasked("****abcd") {
		t.Error("isMasked should return true for masked values")
	}
	if isMasked("xoxb-1234") {
		t.Error("isMasked should return false for unmasked values")
	}
	if isMasked("") {
		t.Error("isMasked should return false for empty string")
	}
}

func TestIsDirectMessage(t *testing.T) {
	tests := []struct {
		id   string
		want bool
	}{
		{"D12345", true},
		{"C12345", false},
		{"G12345", false},
		{"", false},
	}
	for _, tt := range tests {
		got := isDirectMessage(tt.id)
		if got != tt.want {
			t.Errorf("isDirectMessage(%q) = %v, want %v", tt.id, got, tt.want)
		}
	}
}
