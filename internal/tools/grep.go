// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tools

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/batalabs/muxd/internal/permissions"
	"github.com/batalabs/muxd/internal/provider"
)

func grepTool() ToolDef {
	return ToolDef{
		Spec: provider.ToolSpec{
			Name:        "grep",
			Description: "Search file contents for a regex pattern. Returns matching lines as file:line:content. Use include to filter by extension (e.g. '*.go'). Use context_lines for surrounding context. Only call once per query -do not repeat with the same pattern.",
			Properties: map[string]provider.ToolProp{
				"pattern":       {Type: "string", Description: "Regular expression pattern to search for"},
				"path":          {Type: "string", Description: "Directory or file to search (default: current directory)"},
				"include":       {Type: "string", Description: "Glob pattern to filter files (e.g. '*.go', '*.js')"},
				"context_lines": {Type: "integer", Description: "Number of lines to show before and after each match (like grep -C)"},
			},
			Required: []string{"pattern"},
		},
		Execute: func(input map[string]any, ctx *ToolContext) (string, error) {
			pattern, ok := input["pattern"].(string)
			if !ok || pattern == "" {
				return "", fmt.Errorf("pattern is required")
			}

			if len(pattern) > 8<<10 {
				return "", fmt.Errorf("grep pattern exceeds 8 KiB")
			}
			re, err := regexp.Compile(pattern)
			if err != nil {
				return "", fmt.Errorf("invalid regex: %w", err)
			}

			searchPath := "."
			if v, ok := input["path"].(string); ok && v != "" {
				searchPath = v
			}
			searchPath = workspacePath(searchPath, ctx)
			if err := checkCredentialRead(searchPath, toolCwd(ctx)); err != nil {
				return "", err
			}

			include := ""
			if v, ok := input["include"].(string); ok {
				include = v
			}

			contextLines := 0
			if v, ok := input["context_lines"].(float64); ok && v > 0 {
				contextLines = int(min(v, 10))
			}

			parent := context.Background()
			if ctx != nil && ctx.Ctx != nil {
				parent = ctx.Ctx
			}
			grepContext, cancel := context.WithTimeout(parent, 5*time.Second)
			defer cancel()
			var matches []string
			const maxMatches = 200

			errLimitReached := fmt.Errorf("limit reached")

			walkErr := filepath.WalkDir(searchPath, func(path string, d fs.DirEntry, err error) error {
				if ctxErr := grepContext.Err(); ctxErr != nil {
					return ctxErr
				}
				if err != nil {
					return nil
				}

				if d.IsDir() {
					name := d.Name()
					if (strings.HasPrefix(name, ".") && name != ".") || permissions.IsCredentialPath(path, "") {
						return filepath.SkipDir
					}
					return nil
				}

				if strings.HasPrefix(d.Name(), ".") || permissions.IsCredentialPath(path, "") {
					return nil
				}

				if include != "" {
					matched, _ := filepath.Match(include, d.Name())
					if !matched {
						return nil
					}
				}

				info, err := d.Info()
				if err != nil || !info.Mode().IsRegular() || info.Size() > 1024*1024 || IsDeniedConfigFile(path, toolCwd(ctx)) {
					return nil
				}

				data, err := os.ReadFile(path)
				if err != nil {
					return nil
				}

				if IsBinary(data) {
					return nil
				}

				lines := strings.Split(string(data), "\n")

				if contextLines == 0 {
					for i, line := range lines {
						if re.MatchString(line) {
							matches = append(matches, fmt.Sprintf("%s:%d:%s", path, i+1, limitToolText(line)))
							if len(matches) >= maxMatches {
								return errLimitReached
							}
						}
					}
					return nil
				}

				// Context lines mode: collect matching line indices, then
				// emit groups with context and -- separators.
				var matchIndices []int
				for i, line := range lines {
					if re.MatchString(line) {
						matchIndices = append(matchIndices, i)
					}
				}
				if len(matchIndices) == 0 {
					return nil
				}

				// Build set of lines to show.
				show := make(map[int]bool)
				for _, idx := range matchIndices {
					lo := idx - contextLines
					if lo < 0 {
						lo = 0
					}
					hi := idx + contextLines
					if hi >= len(lines) {
						hi = len(lines) - 1
					}
					for j := lo; j <= hi; j++ {
						show[j] = true
					}
				}

				// Emit lines in order, inserting -- between non-contiguous groups.
				prevEmitted := -2
				matchSet := make(map[int]bool, len(matchIndices))
				for _, idx := range matchIndices {
					matchSet[idx] = true
				}
				for i := 0; i < len(lines); i++ {
					if !show[i] {
						continue
					}
					if prevEmitted >= 0 && i > prevEmitted+1 {
						matches = append(matches, "--")
					}
					prefix := " "
					if matchSet[i] {
						prefix = ":"
					}
					matches = append(matches, fmt.Sprintf("%s:%d%s%s", path, i+1, prefix, limitToolText(lines[i])))
					prevEmitted = i
					if len(matches) >= maxMatches {
						return errLimitReached
					}
				}

				return nil
			})

			if err := grepContext.Err(); err != nil {
				return "", fmt.Errorf("grep interrupted: %w", err)
			}
			if len(matches) == 0 {
				return "No matches found.", nil
			}

			result := strings.Join(matches, "\n")
			if walkErr == errLimitReached {
				result += fmt.Sprintf("\n... (truncated at %d matches)", maxMatches)
			}
			return limitToolText(result), nil
		},
	}
}
