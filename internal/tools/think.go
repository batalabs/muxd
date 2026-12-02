// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tools

import (
	"fmt"
	"strings"

	"github.com/batalabs/muxd/internal/provider"
)

func thinkTool() ToolDef {
	return ToolDef{
		Spec: provider.ToolSpec{
			Name: "think",
			Description: "Use this tool to reason through a problem before acting. " +
				"Write out your analysis, consider tradeoffs, identify edge cases, or " +
				"plan a sequence of steps. The thought is shown to the user as a reasoning " +
				"block and included in context. Use this freely whenever a task is ambiguous, " +
				"complex, or benefits from explicit planning before tool use.",
			Properties: map[string]provider.ToolProp{
				"thought": {
					Type:        "string",
					Description: "Your reasoning, analysis, or plan. Think step by step. No length limit.",
				},
			},
			Required: []string{"thought"},
		},
		Execute: func(input map[string]any, _ *ToolContext) (string, error) {
			thought, _ := input["thought"].(string)
			if strings.TrimSpace(thought) == "" {
				return "", fmt.Errorf("thought is required and must not be empty")
			}
			return thought, nil
		},
	}
}
