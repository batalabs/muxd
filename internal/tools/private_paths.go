// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tools

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/batalabs/muxd/internal/config"
)

// IsProtectedStoragePath keeps internal muxd and Codex state out of workspace tools.
func IsProtectedStoragePath(path string) bool {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return false
	}
	canonical := resolveExistingParents(absolute)
	home, _ := os.UserHomeDir()
	roots := []string{config.ConfigDir(), os.Getenv("CODEX_HOME")}
	if home != "" {
		roots = append(roots, filepath.Join(home, ".local", "share", "muxd"), filepath.Join(home, ".codex"))
	}
	for _, root := range roots {
		if root == "" {
			continue
		}
		absRoot, err := filepath.Abs(root)
		if err == nil && (pathWithin(absRoot, absolute) || pathWithin(resolveExistingParents(absRoot), canonical)) {
			return true
		}
	}
	return false
}

func pathWithin(root, candidate string) bool {
	relative, err := filepath.Rel(root, candidate)
	return err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}

// resolveExistingParents evaluates every symlink in path, including a dangling
// final link, falling back to path itself when resolution fails.
func resolveExistingParents(path string) string {
	if resolved, err := resolveLinks(path, 0); err == nil {
		return resolved
	}
	return path
}
