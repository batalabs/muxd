// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package config

import (
	"sort"
	"strings"
)

var spinnerStyleAliases = map[string]string{
	"line":      "line",
	"dot":       "dot",
	"mini-dot":  "mini-dot",
	"minidot":   "mini-dot",
	"jump":      "jump",
	"pulse":     "pulse",
	"points":    "points",
	"globe":     "globe",
	"moon":      "moon",
	"monkey":    "monkey",
	"meter":     "meter",
	"hamburger": "hamburger",
	"ellipsis":  "ellipsis",
}

// NormalizeSpinnerStyle returns the canonical spinner style name.
func NormalizeSpinnerStyle(value string) (string, bool) {
	key := strings.ToLower(strings.TrimSpace(value))
	if key == "" {
		return "mini-dot", true
	}
	style, ok := spinnerStyleAliases[key]
	return style, ok
}

// SpinnerStyleNames returns supported spinner style names.
func SpinnerStyleNames() []string {
	return []string{
		"line", "dot", "mini-dot", "jump", "pulse", "points",
		"globe", "moon", "monkey", "meter", "hamburger", "ellipsis",
	}
}

// emojiPresets maps short names to their Unicode emoji for footer.emoji config.
var emojiPresets = map[string]string{
	"devil":   "\U0001f608",
	"imp":     "\U0001f47f",
	"fire":    "\U0001f525",
	"rocket":  "\U0001f680",
	"star":    "\u2b50",
	"bolt":    "\u26a1",
	"heart":   "\u2764\ufe0f",
	"skull":   "\U0001f480",
	"ghost":   "\U0001f47b",
	"alien":   "\U0001f47e",
	"robot":   "\U0001f916",
	"diamond": "\U0001f48e",
	"snake":   "\U0001f40d",
	"cat":     "\U0001f431",
	"dog":     "\U0001f436",
	"none":    FooterEmojiNone,
	"off":     FooterEmojiNone,
	"muxd":    FooterEmojiMark,
}

// Footer emoji values with a special meaning. An empty value means the
// default, DefaultFooterEmoji.
const (
	// FooterEmojiNone hides the footer emoji. It is stored explicitly
	// because an empty value means "use the default".
	FooterEmojiNone = "none"
	// FooterEmojiMark shows muxd's own plain-text mark instead of a colour
	// emoji, so it looks the same in every terminal and font.
	FooterEmojiMark = "muxd"
	// DefaultFooterEmoji is shown when the user has not chosen one.
	DefaultFooterEmoji = "😈"
)

// ResolveEmoji maps a preset name to its emoji, or returns the value as-is.
func ResolveEmoji(value string) string {
	lower := strings.ToLower(strings.TrimSpace(value))
	if emoji, ok := emojiPresets[lower]; ok {
		return emoji
	}
	return value
}

// EmojiPresetNames returns sorted preset names for display.
func EmojiPresetNames() []string {
	names := make([]string, 0, len(emojiPresets))
	for k := range emojiPresets {
		if k != "off" && k != "none" && k != FooterEmojiMark {
			names = append(names, k)
		}
	}
	sort.Strings(names)
	return names
}
