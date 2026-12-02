// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tools

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/batalabs/muxd/internal/config"
	"github.com/batalabs/muxd/internal/diff"
	"github.com/batalabs/muxd/internal/docread"
	"github.com/batalabs/muxd/internal/provider"
)

func workspacePath(path string, ctx *ToolContext) string {
	if ctx == nil || ctx.Cwd == "" || filepath.IsAbs(path) || filepath.VolumeName(path) != "" {
		return path
	}
	return filepath.Join(ctx.Cwd, path)
}

// toolCwd returns the working directory a tool call runs in.
func toolCwd(ctx *ToolContext) string {
	if ctx == nil {
		return ""
	}
	return ctx.Cwd
}

func fileReadTool() ToolDef {
	return ToolDef{
		Spec: provider.ToolSpec{
			Name:        "file_read",
			Description: "Read a file's contents with line numbers. Use offset and limit for large files. Read before editing to get exact text.",
			Properties: map[string]provider.ToolProp{
				"path":   {Type: "string", Description: "Absolute or relative file path to read"},
				"offset": {Type: "integer", Description: "Line number to start reading from (1-based, default: 1)"},
				"limit":  {Type: "integer", Description: "Maximum number of lines to read (default: all)"},
			},
			Required: []string{"path"},
		},
		Execute: func(input map[string]any, ctx *ToolContext) (string, error) {
			path, ok := input["path"].(string)
			if !ok || path == "" {
				return "", fmt.Errorf("path is required")
			}

			path = workspacePath(path, ctx)
			if IsDeniedConfigFile(path, toolCwd(ctx)) {
				return "", fmt.Errorf("access denied: %s contains secrets and cannot be read by the agent", filepath.Base(path))
			}
			if err := checkCredentialRead(path, toolCwd(ctx)); err != nil {
				return "", err
			}

			info, err := os.Stat(path)
			if err != nil {
				return "", fmt.Errorf("reading %s: %w", path, err)
			}
			if !info.Mode().IsRegular() || info.Size() > maxFileRead {
				return "", fmt.Errorf("file_read requires a regular file of at most 16 MiB")
			}
			offset := 1
			if v, ok := input["offset"].(float64); ok && v > 0 {
				offset = int(min(v, 1<<30))
			}

			limit := 0
			if v, ok := input["limit"].(float64); ok && v > 0 {
				limit = int(min(v, 1<<30))
			}

			ext := strings.ToLower(filepath.Ext(path))
			if docread.CanExtract(ext) {
				text, err := docread.Extract(path)
				if err != nil {
					return "", fmt.Errorf("reading document: %w", err)
				}
				header := fmt.Sprintf("[Extracted from %s (%s)]\n\n", filepath.Base(path), strings.TrimPrefix(ext, "."))
				fullText := header + text
				lines := strings.Split(fullText, "\n")
				start := 0
				if offset > 1 {
					start = offset - 1
					if start >= len(lines) {
						start = len(lines)
					}
				}
				end := len(lines)
				if limit > 0 {
					end = start + limit
					if end > len(lines) {
						end = len(lines)
					}
				}
				return limitToolText(strings.Join(lines[start:end], "\n")), nil
			}

			file, err := os.Open(path)
			if err != nil {
				return "", fmt.Errorf("reading %s: %w", path, err)
			}
			defer file.Close()
			data, err := io.ReadAll(io.LimitReader(file, maxFileRead+1))
			if err != nil {
				return "", fmt.Errorf("reading %s: %w", path, err)
			}

			if len(data) > maxFileRead {
				return "", fmt.Errorf("file_read requires a file of at most 16 MiB")
			}
			text := strings.ReplaceAll(string(data), "\r\n", "\n")
			lines := strings.Split(text, "\n")

			if limit == 0 {
				limit = len(lines)
			}

			start := offset - 1
			if start < 0 {
				start = 0
			}
			if start > len(lines) {
				start = len(lines)
			}
			end := start + limit
			if end > len(lines) {
				end = len(lines)
			}

			var b strings.Builder
			for i := start; i < end; i++ {
				fmt.Fprintf(&b, "%4d │ %s\n", i+1, lines[i])
			}

			return limitToolText(b.String()), nil
		},
	}
}

func fileWriteTool() ToolDef {
	return ToolDef{
		Spec: provider.ToolSpec{
			Name:        "file_write",
			Description: "Create or overwrite a file. Parent directories are created automatically. Prefer file_edit for modifying existing files.",
			Properties: map[string]provider.ToolProp{
				"path":    {Type: "string", Description: "File path to write to"},
				"content": {Type: "string", Description: "Content to write to the file"},
			},
			Required: []string{"path", "content"},
		},
		Execute: func(input map[string]any, ctx *ToolContext) (string, error) {
			path, ok := input["path"].(string)
			if !ok || path == "" {
				return "", fmt.Errorf("path is required")
			}
			path = workspacePath(path, ctx)
			if err := checkWritable(path, toolCwd(ctx)); err != nil {
				return "", err
			}
			content, _ := input["content"].(string)

			oldBytes, readErr := os.ReadFile(path)
			isNew := readErr != nil

			dir := filepath.Dir(path)
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return "", fmt.Errorf("creating directories: %w", err)
			}

			if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
				return "", fmt.Errorf("writing %s: %w", path, err)
			}

			lines := strings.Count(content, "\n") + 1
			result := fmt.Sprintf("Wrote %d bytes (%d lines) to %s", len(content), lines, path)

			if !isNew {
				d := diff.ComputeUnifiedDiff(string(oldBytes), content, filepath.Base(path))
				if d != "" {
					result += diff.DiffSentinel + d
				}
			}

			return result, nil
		},
	}
}

func fileEditTool() ToolDef {
	return ToolDef{
		Spec: provider.ToolSpec{
			Name:        "file_edit",
			Description: "Replace exact text in a file. old_string must match exactly once (or use replace_all for bulk changes). Always read the file first to get the exact text to match.",
			Properties: map[string]provider.ToolProp{
				"path":        {Type: "string", Description: "File path"},
				"old_string":  {Type: "string", Description: "Exact text to find"},
				"new_string":  {Type: "string", Description: "Text to replace it with"},
				"replace_all": {Type: "boolean", Description: "Replace all occurrences instead of requiring exactly one (default: false)"},
			},
			Required: []string{"path", "old_string", "new_string"},
		},
		Execute: func(input map[string]any, ctx *ToolContext) (string, error) {
			path, ok := input["path"].(string)
			if !ok || path == "" {
				return "", fmt.Errorf("path is required")
			}
			path = workspacePath(path, ctx)
			if err := checkWritable(path, toolCwd(ctx)); err != nil {
				return "", err
			}
			oldStr, ok := input["old_string"].(string)
			if !ok || oldStr == "" {
				return "", fmt.Errorf("old_string is required")
			}
			newStr, _ := input["new_string"].(string)

			replaceAll := false
			if v, ok := input["replace_all"].(bool); ok {
				replaceAll = v
			}

			data, err := os.ReadFile(path)
			if err != nil {
				return "", fmt.Errorf("reading %s: %w", path, err)
			}

			content := string(data)
			count := strings.Count(content, oldStr)
			if count == 0 {
				return "", fmt.Errorf("old_string not found in %s", path)
			}

			var newContent string
			if replaceAll {
				newContent = strings.ReplaceAll(content, oldStr, newStr)
			} else {
				if count > 1 {
					return "", fmt.Errorf("old_string found %d times in %s (must match exactly once, or set replace_all)", count, path)
				}
				newContent = strings.Replace(content, oldStr, newStr, 1)
			}

			if err := os.WriteFile(path, []byte(newContent), 0o644); err != nil {
				return "", fmt.Errorf("writing %s: %w", path, err)
			}

			result := fmt.Sprintf("Edited %s: replaced %d occurrence(s) of %d bytes with %d bytes", path, count, len(oldStr), len(newStr))
			d := diff.ComputeUnifiedDiff(content, newContent, filepath.Base(path))
			if d != "" {
				result += diff.DiffSentinel + d
			}
			return result, nil
		},
	}
}

// checkWritable rejects writes to files the agent may not read, since the
// diff returned by a write would otherwise disclose their contents. cwd is
// the tool call's working directory.
func checkWritable(path, cwd string) error {
	if IsDeniedConfigFile(path, cwd) {
		return fmt.Errorf("access denied: %s contains secrets and cannot be modified by the agent", filepath.Base(path))
	}
	return nil
}

// IsDeniedConfigFile checks if a path resolves to a config file that contains
// secrets (config.json) and should not be readable by the agent. cwd is the
// tool call's working directory, whose config.json is also denied; when it is
// empty the process working directory is used.
func IsDeniedConfigFile(path, cwd string) bool {
	if IsProtectedStoragePath(path) {
		return true
	}
	absPath, err := filepath.Abs(path)
	if err != nil {
		return false
	}
	equal := func(path string) bool {
		match := func(a, b string) bool {
			if runtime.GOOS == "windows" {
				return strings.EqualFold(a, b)
			}
			return a == b
		}
		target := filepath.Clean(path)
		if match(absPath, target) {
			return true
		}
		resolvedPath, resolveErr := filepath.EvalSymlinks(absPath)
		resolvedTarget, targetErr := filepath.EvalSymlinks(target)
		return resolveErr == nil && targetErr == nil && match(resolvedPath, resolvedTarget)
	}

	// Check config.json in config dir
	configPath := config.ConfigFilePath()
	if configPath != "" {
		if equal(configPath) {
			return true
		}
	}

	if cwd == "" {
		cwd, _ = Getwd()
	}
	configInCwd := filepath.Clean(filepath.Join(cwd, "config.json"))
	return equal(configInCwd)
}

// IsBinary reports whether data looks like binary content.
func IsBinary(data []byte) bool {
	check := data
	if len(check) > 512 {
		check = check[:512]
	}
	for _, b := range check {
		if b == 0 {
			return true
		}
	}
	return false
}
