// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tools

import (
	"fmt"

	"github.com/batalabs/muxd/internal/provider"
)

func askUserTool() ToolDef {
	return ToolDef{
		Spec: provider.ToolSpec{
			Name:        "ask_user",
			Description: "Ask the user a question and wait for their response. Use when you need clarification, a decision, or confirmation before proceeding. The agent loop will pause until the user replies.",
			Properties: map[string]provider.ToolProp{
				"question": {Type: "string", Description: "The question to ask the user"},
			},
			Required: []string{"question"},
		},
		Execute: func(input map[string]any, ctx *ToolContext) (string, error) {
			// ask_user is special-cased in the agent loop and never executed directly.
			return "", fmt.Errorf("ask_user must be handled by the agent loop")
		},
	}
}
