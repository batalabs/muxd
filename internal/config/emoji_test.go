// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package config

import "testing"

func TestPreferences_FooterEmoji(t *testing.T) {
	tests := []struct {
		name, value, want string
	}{
		{"preset name resolves to its emoji", "rocket", "\U0001f680"},
		{"none is stored explicitly so it survives a reload", "none", FooterEmojiNone},
		{"off is the same as none", "OFF", FooterEmojiNone},
		{"muxd keeps our own mark", "muxd", FooterEmojiMark},
		{"custom text is kept as typed", "🦀", "🦀"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			useTempConfigDir(t)
			var p Preferences
			if err := p.Set("footer.emoji", tt.value); err != nil {
				t.Fatal(err)
			}
			if p.FooterEmoji != tt.want {
				t.Fatalf("FooterEmoji = %q, want %q", p.FooterEmoji, tt.want)
			}
			if err := SavePreferences(p); err != nil {
				t.Fatal(err)
			}
			if got := LoadPreferences().FooterEmoji; got != tt.want {
				t.Fatalf("after reload FooterEmoji = %q, want %q", got, tt.want)
			}
		})
	}
}
