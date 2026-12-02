// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package provider

import (
	"bufio"
	"io"
	"strings"
	"unicode/utf8"
)

// maxStreamLineSize caps a single SSE or NDJSON line. Large tool inputs
// (whole files passed to write tools) arrive as one line, so the cap is far
// above anything a normal response produces.
const maxStreamLineSize = 16 << 20

// maxToolResultBytes caps a tool result sent back to a model.
const maxToolResultBytes = 10000

// newStreamScanner returns a line scanner for a streamed response body.
func newStreamScanner(r io.Reader) *bufio.Scanner {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), maxStreamLineSize)
	return scanner
}

// sseData returns the payload of an SSE "data" line. The SSE spec allows the
// colon to be followed by one optional space, so "data:x" and "data: x" both
// carry "x".
func sseData(line string) (string, bool) {
	data, ok := strings.CutPrefix(line, "data:")
	if !ok {
		return "", false
	}
	return strings.TrimPrefix(data, " "), true
}

// truncateToolResult shortens s to at most maxToolResultBytes plus a marker,
// cutting on a rune boundary so no UTF-8 character is split.
func truncateToolResult(s string) string {
	if len(s) <= maxToolResultBytes {
		return s
	}
	cut := maxToolResultBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "\n... (truncated for context)"
}
