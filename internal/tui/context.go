// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/batalabs/muxd/internal/docread"
)

var atRefRe = regexp.MustCompile(`@([^\s@]+)`)

// ExpandAtReferences inlines @file and @folder references into the user message.
func ExpandAtReferences(text, cwd string) string {
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	return atRefRe.ReplaceAllStringFunc(text, func(match string) string {
		ref := strings.TrimPrefix(match, "@")
		ref = strings.TrimSuffix(ref, "/")
		if ref == "" {
			return match
		}
		path := ref
		if cwd != "" && !filepath.IsAbs(path) {
			path = filepath.Join(cwd, ref)
		}
		info, err := os.Stat(path)
		if err != nil {
			return match
		}
		if info.IsDir() {
			entries, err := os.ReadDir(path)
			if err != nil {
				return match
			}
			var names []string
			for i, e := range entries {
				if i >= 50 {
					names = append(names, "...")
					break
				}
				names = append(names, e.Name())
			}
			return fmt.Sprintf("[Directory: %s]\n%s\n", ref, strings.Join(names, "\n"))
		}
		if body, err := docread.Extract(path); err == nil && body != "" {
			return fmt.Sprintf("[File: %s]\n%s\n", ref, body)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return match
		}
		if len(data) > 100*1024 {
			return fmt.Sprintf("[File: %s — truncated, %d bytes]\n%s\n", ref, len(data), string(data[:100*1024]))
		}
		return fmt.Sprintf("[File: %s]\n%s\n", ref, string(data))
	})
}
