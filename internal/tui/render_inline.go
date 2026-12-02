// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"strings"
)

// FindSafeFlushPoint returns the byte length of unflushed content that is safe
// to push to scrollback. It returns 0 if nothing is ready yet.
func FindSafeFlushPoint(s string) int {
	// Need at least 10 newlines in the unflushed portion.
	nlCount := 0
	for _, ch := range s {
		if ch == '\n' {
			nlCount++
		}
	}
	if nlCount < 10 {
		return 0
	}

	// Find the last paragraph boundary (\n\n).
	splitIdx := strings.LastIndex(s, "\n\n")
	if splitIdx < 0 {
		return 0
	}
	// Include the double newline in the flushed prefix.
	candidate := splitIdx + 2

	// Count code fences in the candidate prefix.
	prefix := s[:candidate]
	fenceCount := strings.Count(prefix, "```")
	if fenceCount%2 == 0 {
		return candidate
	}

	// Odd fence count means we're inside a code block.
	// Back up to the paragraph boundary before the last "```".
	lastFence := strings.LastIndex(prefix, "```")
	if lastFence < 0 {
		return 0
	}
	// Find paragraph boundary before that fence.
	backup := strings.LastIndex(prefix[:lastFence], "\n\n")
	if backup < 0 {
		return 0
	}
	backupCandidate := backup + 2

	// Verify the backed-up prefix has balanced fences.
	backupPrefix := s[:backupCandidate]
	if strings.Count(backupPrefix, "```")%2 != 0 {
		return 0
	}
	return backupCandidate
}

// findThinkingFlushPoint returns the byte length of unflushed thinking content
// that is safe to push to scrollback. It flushes at any paragraph boundary
// (\n\n), making it suitable for shorter thinking content that does not
// accumulate as many lines as regular assistant output.
func findThinkingFlushPoint(s string) int {
	idx := strings.LastIndex(s, "\n\n")
	if idx < 0 {
		return 0
	}
	return idx + 2
}
