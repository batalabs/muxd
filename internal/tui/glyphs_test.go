// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"strings"
	"testing"
)

// emojiCapable are characters Windows Terminal may draw from a colour emoji
// font when the text font lacks them. U+2733 "✳" becomes a green square,
// which is what users saw blinking in the working line.
var emojiCapable = []rune{'✳', '✴', '◼', '◻', '▪', '▫', '▶', '◀', '⬛', '⬜', '✅', '✔', '✖', '❇', '⭐'}

func TestGlyphs_AvoidEmojiPresentation(t *testing.T) {
	sets := map[string][]string{
		"working frames": workFrames,
		"spinner frames": spinFrames,
		"markers": {glyphBullet, glyphDot, glyphOpenDot, glyphChevron, glyphMark, glyphFail, glyphTodo,
			glyphTodoDone, glyphTodoNow, glyphResult, glyphCursor, bulletForDepth(0), bulletForDepth(2), bulletForDepth(4)},
	}
	for name, glyphs := range sets {
		for _, g := range glyphs {
			for _, bad := range emojiCapable {
				if strings.ContainsRune(g, bad) {
					t.Errorf("%s: %q can render as a colour emoji", name, g)
				}
			}
		}
	}
}
