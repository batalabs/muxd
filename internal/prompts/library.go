// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

// Package prompts contains the versioned native prompt library.
package prompts

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

type Definition struct {
	ID           string
	Input        string
	Instructions string
	Evidence     string
}

var library = []Definition{
	{"explain@1", "repository area", "Explain the requested part of the repository. Read relevant entry points and their callers. Keep the workspace unchanged.", "Cite file paths and symbols, describe the execution path, and flag any assumption."},
	{"diagnose@1", "failing test or error", "Trace the reported failure from the test to the responsible code. Use a focused check when useful. Keep the workspace unchanged.", "Report the command run, observed failure, and the smallest supported explanation."},
	{"edit@1", "requested change", "Make the smallest change that meets the request. Check existing behavior and test what changed.", "List touched files, the verification result, and anything still unverified."},
	{"review@1", "diff scope", "Review the requested diff for correctness and regression risk. Keep the workspace unchanged.", "Report findings in severity order with paths and lines. State which checks were run."},
	{"upgrade@1", "dependency or package group", "Assess a dependency upgrade using its current version, compatibility requirements, and release notes. Keep the workspace unchanged.", "Name the current and candidate versions, migration steps, verification commands, and rollback path."},
}

func List() []Definition {
	return append([]Definition(nil), library...)
}

func Render(id, input string) (string, error) {
	input = strings.TrimSpace(input)
	for _, item := range library {
		name, _, _ := strings.Cut(item.ID, "@")
		if id != item.ID && id != name {
			continue
		}
		if input == "" || len(input) > 16<<10 || !utf8.ValidString(input) {
			return "", fmt.Errorf("%s needs a valid %s of at most 16 KiB", item.ID, item.Input)
		}
		return fmt.Sprintf("Prompt %s\n\n%s\n\nExpected evidence\n%s\n\n%s\n%s", item.ID, item.Instructions, item.Evidence, item.Input, input), nil
	}
	return "", fmt.Errorf("unknown prompt %q", id)
}
