// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tools

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/batalabs/muxd/internal/permissions"
	"github.com/batalabs/muxd/internal/provider"
)

// hiddenDirs is the set of directory names to skip during listing/walking.
var hiddenDirs = map[string]bool{
	".git": true, ".hg": true, ".svn": true, ".idea": true, ".vscode": true,
	"node_modules": true, "__pycache__": true, ".DS_Store": true,
}

func listFilesTool() ToolDef {
	return ToolDef{
		Spec: provider.ToolSpec{
			Name:        "list_files",
			Description: "List files and directories in a path. Use to explore project structure before reading files. Directories have a / suffix. Skips .git, node_modules, and other generated directories.",
			Properties: map[string]provider.ToolProp{
				"path":      {Type: "string", Description: "Directory path to list (default: current directory)"},
				"recursive": {Type: "boolean", Description: "List files recursively (default: false)"},
				"include":   {Type: "string", Description: "Glob pattern to filter file names (e.g. '*.go')"},
			},
			Required: []string{},
		},
		Execute: func(input map[string]any, ctx *ToolContext) (string, error) {
			dirPath := "."
			if v, ok := input["path"].(string); ok && v != "" {
				dirPath = v
			}
			dirPath = workspacePath(dirPath, ctx)
			if err := checkCredentialRead(dirPath, toolCwd(ctx)); err != nil {
				return "", err
			}

			recursive := false
			if v, ok := input["recursive"].(bool); ok {
				recursive = v
			}

			include := ""
			if v, ok := input["include"].(string); ok {
				include = v
			}

			const maxEntries = 500

			// Check if path contains glob metacharacters.
			if strings.ContainsAny(dirPath, "*?[") {
				return listFilesGlob(dirPath, maxEntries)
			}

			info, err := os.Stat(dirPath)
			if err != nil {
				return "", fmt.Errorf("stat %s: %w", dirPath, err)
			}
			if !info.IsDir() {
				return "", fmt.Errorf("%s is not a directory", dirPath)
			}

			if !recursive {
				return listFilesFlat(dirPath, include, maxEntries)
			}
			return listFilesRecursive(dirPath, include, maxEntries)
		},
	}
}

func listFilesFlat(dirPath, include string, maxEntries int) (string, error) {
	entries, err := os.ReadDir(dirPath)
	if err != nil {
		return "", fmt.Errorf("reading directory %s: %w", dirPath, err)
	}

	var results []string
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		if hiddenDirs[name] || permissions.IsCredentialPath(filepath.Join(dirPath, name), "") {
			continue
		}
		if include != "" && !e.IsDir() {
			matched, _ := filepath.Match(include, name)
			if !matched {
				continue
			}
		}
		if e.IsDir() {
			results = append(results, name+"/")
		} else {
			results = append(results, name)
		}
		if len(results) >= maxEntries {
			break
		}
	}

	if len(results) == 0 {
		return "No entries found.", nil
	}
	result := strings.Join(results, "\n")
	if len(results) >= maxEntries {
		result += fmt.Sprintf("\n... (truncated at %d entries)", maxEntries)
	}
	return result, nil
}

func listFilesRecursive(dirPath, include string, maxEntries int) (string, error) {
	var results []string
	errLimit := fmt.Errorf("limit")

	walkErr := filepath.WalkDir(dirPath, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if (strings.HasPrefix(name, ".") && name != ".") || hiddenDirs[name] || permissions.IsCredentialPath(path, "") {
				return filepath.SkipDir
			}
			// Skip the root directory itself.
			if path == dirPath {
				return nil
			}
		}
		if strings.HasPrefix(name, ".") || permissions.IsCredentialPath(path, "") {
			return nil
		}

		rel, _ := filepath.Rel(dirPath, path)
		if rel == "." {
			return nil
		}
		// Normalize to forward slashes for consistent output.
		rel = filepath.ToSlash(rel)

		if include != "" && !d.IsDir() {
			matched, _ := filepath.Match(include, name)
			if !matched {
				return nil
			}
		}

		if d.IsDir() {
			results = append(results, rel+"/")
		} else {
			results = append(results, rel)
		}
		if len(results) >= maxEntries {
			return errLimit
		}
		return nil
	})

	if len(results) == 0 {
		return "No entries found.", nil
	}

	sort.Strings(results)
	result := strings.Join(results, "\n")
	if walkErr == errLimit {
		result += fmt.Sprintf("\n... (truncated at %d entries)", maxEntries)
	}
	return result, nil
}

func listFilesGlob(pattern string, maxEntries int) (string, error) {
	matches, err := filepath.Glob(pattern)
	if err != nil {
		return "", fmt.Errorf("invalid glob pattern: %w", err)
	}
	if len(matches) == 0 {
		return "No entries found.", nil
	}

	var results []string
	for _, m := range matches {
		name := filepath.Base(m)
		if strings.HasPrefix(name, ".") || isCredentialFile(m, "") {
			continue
		}
		info, err := os.Stat(m)
		if err != nil {
			continue
		}
		entry := filepath.ToSlash(m)
		if info.IsDir() {
			entry += "/"
		}
		results = append(results, entry)
		if len(results) >= maxEntries {
			break
		}
	}

	if len(results) == 0 {
		return "No entries found.", nil
	}
	result := strings.Join(results, "\n")
	if len(results) >= maxEntries {
		result += fmt.Sprintf("\n... (truncated at %d entries)", maxEntries)
	}
	return result, nil
}
