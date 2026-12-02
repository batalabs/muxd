// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

// Package projectrules loads project instruction files (AGENTS.md, CLAUDE.md, MUXD.md).
package projectrules

import (
	"os"
	"path/filepath"
	"strings"
)

// Filenames is the search order for project rules (first found wins per file, all are merged).
var Filenames = []string{"MUXD.md", "AGENTS.md", "CLAUDE.md"}

// Load reads project rules from the working directory and parent directories (up to git root or 3 levels).
func Load(cwd string) string {
	if cwd == "" {
		return ""
	}
	abs, err := filepath.Abs(cwd)
	if err != nil {
		abs = cwd
	}

	var sections []string
	seen := map[string]bool{}
	dir := abs
	for depth := 0; depth < 4; depth++ {
		for _, name := range Filenames {
			path := filepath.Join(dir, name)
			if seen[path] {
				continue
			}
			data, err := os.ReadFile(path)
			if err != nil {
				continue
			}
			seen[path] = true
			text := strings.TrimSpace(string(data))
			if text == "" {
				continue
			}
			rel, _ := filepath.Rel(abs, path)
			if rel == "." {
				rel = name
			}
			sections = append(sections, "# Project rules ("+rel+")\n"+text)
		}
		if isGitRoot(dir) {
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return strings.Join(sections, "\n\n")
}

func isGitRoot(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, ".git"))
	return err == nil
}

// FormatForPrompt wraps loaded rules for injection into the system prompt.
func FormatForPrompt(rules string) string {
	rules = strings.TrimSpace(rules)
	if rules == "" {
		return ""
	}
	return "Project Rules (from AGENTS.md / CLAUDE.md / MUXD.md):\n" + rules
}
