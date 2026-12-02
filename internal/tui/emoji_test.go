// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/batalabs/muxd/internal/config"
)

func TestFooterEmojiGlyph(t *testing.T) {
	tests := []struct {
		name, value, want string
	}{
		{"unset shows the default devil", "", config.DefaultFooterEmoji},
		{"none hides it", config.FooterEmojiNone, ""},
		{"muxd shows our text mark", config.FooterEmojiMark, glyphMark},
		{"anything else is shown as typed", "🚀", "🚀"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ansi.Strip(footerEmojiGlyph(tt.value)); got != tt.want {
				t.Fatalf("footerEmojiGlyph(%q) = %q, want %q", tt.value, got, tt.want)
			}
		})
	}
}

func TestNewEmojiPicker_Selection(t *testing.T) {
	tests := []struct {
		name, current, wantName string
	}{
		{"unset selects the default devil", "", "devil"},
		{"none is selectable", config.FooterEmojiNone, "none"},
		{"muxd mark is selectable", config.FooterEmojiMark, "muxd"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := NewEmojiPicker(tt.current).SelectedName(); got != tt.wantName {
				t.Fatalf("selected %q, want %q", got, tt.wantName)
			}
		})
	}
}
