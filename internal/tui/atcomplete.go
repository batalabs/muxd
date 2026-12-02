// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"os"
	"path/filepath"
	"strings"
)

// atTrigger returns the @-reference prefix being typed at the cursor, or "" if none.
// Example: "fix bug in @internal/tu" -> "internal/tu"
func atTrigger(input string, cursor int) string {
	if cursor < 0 || cursor > len(input) {
		cursor = len(input)
	}
	before := input[:cursor]
	at := strings.LastIndex(before, "@")
	if at < 0 {
		return ""
	}
	// Must be start of token (whitespace or beginning before @)
	if at > 0 {
		prev := before[at-1]
		if prev != ' ' && prev != '\n' && prev != '\t' {
			return ""
		}
	}
	ref := before[at+1:]
	if strings.ContainsAny(ref, " \n\t") {
		return ""
	}
	return ref
}

// ComputeAtCompletions returns file/folder candidates for an @-reference prefix.
func ComputeAtCompletions(cwd, partial string) []string {
	if cwd == "" {
		var err error
		cwd, err = os.Getwd()
		if err != nil {
			return nil
		}
	}
	partial = strings.TrimSpace(partial)
	dir := cwd
	base := partial
	if partial != "" {
		if strings.Contains(partial, "/") || strings.Contains(partial, `\`) {
			clean := filepath.Clean(filepath.Join(cwd, partial))
			dir = filepath.Dir(clean)
			base = filepath.Base(clean)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") && base == "" {
			continue
		}
		if base != "" && !strings.HasPrefix(strings.ToLower(name), strings.ToLower(base)) {
			continue
		}
		rel := name
		if partial != "" && (strings.Contains(partial, "/") || strings.Contains(partial, `\`)) {
			parent := filepath.Dir(partial)
			if parent != "." && parent != "" {
				rel = filepath.ToSlash(filepath.Join(parent, name))
			}
		}
		if e.IsDir() {
			rel += "/"
		}
		out = append(out, "@"+rel)
		if len(out) >= 40 {
			break
		}
	}
	return out
}
