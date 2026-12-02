// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import "testing"

func TestAtTrigger(t *testing.T) {
	tests := []struct {
		input  string
		cursor int
		want   string
	}{
		{"hello @int", 10, "int"},
		{"@foo bar", 4, "foo"},
		{"no at", 5, ""},
		{"email test@x.com", 14, ""},
	}
	for _, tt := range tests {
		got := atTrigger(tt.input, tt.cursor)
		if got != tt.want {
			t.Errorf("atTrigger(%q, %d) = %q, want %q", tt.input, tt.cursor, got, tt.want)
		}
	}
}
