// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import "strings"

// secretPathPrefixes are routes whose next path segment is a one-time secret.
var secretPathPrefixes = []string{"/join/", "/reset/"}

// loggedPath returns the request path safe for the request log: one-time
// invite and reset secrets carried in the path are replaced.
func loggedPath(path string) string {
	for _, prefix := range secretPathPrefixes {
		if strings.HasPrefix(path, prefix) && len(path) > len(prefix) {
			return prefix + "[redacted]"
		}
	}
	return path
}
