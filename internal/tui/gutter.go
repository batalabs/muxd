// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
)

// The left gutter is the one layout rule for the whole screen, in colour
// and without it: columns 0-1 hold only a marker and a space ("• ", "› ",
// "⚠ ", "✗ ", a spinner), and every piece of content starts at column 2.
// Transcript text, tool children, the input text, the status rows, the
// suggestion and dialog contents all follow it.
const gutterWidth = 2

// gutterPad is the blank gutter in front of content without a marker.
const gutterPad = "  "

// gutterMarkers are the glyphs allowed in column 0.
var gutterMarkers = func() map[rune]bool {
	set := map[rune]bool{}
	for _, g := range []string{glyphDot, glyphChevron, glyphWarn, glyphFail, glyphMark, glyphOpenDot,
		glyphBullet, glyphTodo, glyphTodoDone, glyphTodoNow, "‣", "│"} {
		r, _ := utf8.DecodeRuneInString(g)
		set[r] = true
	}
	for _, frames := range [][]string{spinFrames, workFrames} {
		for _, f := range frames {
			r, _ := utf8.DecodeRuneInString(f)
			set[r] = true
		}
	}
	return set
}()

// alignGutter indents every line that would otherwise put content in the
// gutter, so notices, help text and errors from anywhere line up with the
// rest of the transcript. Lines that start with a marker and a space, or
// that are already indented, are left alone. width > 0 keeps indented
// lines from growing past it.
func alignGutter(s string, width int) string {
	if s == "" {
		return s
	}
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		if !needsGutter(ansi.Strip(line)) {
			continue
		}
		line = gutterPad + line
		if width > 0 && ansi.StringWidth(line) > width {
			line = TruncateToWidth(line, width)
		}
		lines[i] = line
	}
	return strings.Join(lines, "\n")
}

// isFrameLine reports whether a plain line is the top or bottom edge of a
// dialog frame, which may start in column 0.
func isFrameLine(plain string) bool {
	return strings.HasPrefix(plain, "╭") || strings.HasPrefix(plain, "╰")
}

// needsGutter reports whether a plain line starts with content in column 0.
func needsGutter(plain string) bool {
	if strings.TrimSpace(plain) == "" || plain[0] == ' ' || isFrameLine(plain) {
		return false
	}
	r, size := utf8.DecodeRuneInString(plain)
	if !gutterMarkers[r] {
		return true
	}
	rest := plain[size:]
	// The prompt's start cursor may fill the space after its marker.
	return rest != "" && rest[0] != ' ' && !strings.HasPrefix(rest, glyphCursorStart)
}
