// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tools

import (
	"fmt"
	"path/filepath"

	"github.com/batalabs/muxd/internal/permissions"
)

// isCredentialFile reports whether path, or the file a symlink at path points
// to, holds credentials (see permissions.IsCredentialPath). Read tools never
// open these, whatever the permission mode.
func isCredentialFile(path, cwd string) bool {
	if permissions.IsCredentialPath(path, cwd) {
		return true
	}
	abs := path
	if !filepath.IsAbs(abs) && cwd != "" {
		abs = filepath.Join(cwd, abs)
	}
	abs, err := filepath.Abs(abs)
	if err != nil {
		return false
	}
	resolved := resolveExistingParents(abs)
	return resolved != abs && permissions.IsCredentialPath(resolved, "")
}

// withoutCredentialPaths drops paths that hold credentials, reusing paths'
// backing array.
func withoutCredentialPaths(paths []string) []string {
	kept := paths[:0]
	for _, p := range paths {
		if !isCredentialFile(p, "") {
			kept = append(kept, p)
		}
	}
	return kept
}

// checkCredentialRead refuses a read tool's explicit target when it holds
// credentials. Directory walks skip such entries instead of failing.
func checkCredentialRead(path, cwd string) error {
	if isCredentialFile(path, cwd) {
		return fmt.Errorf("%s holds credentials; muxd does not read it", path)
	}
	return nil
}
