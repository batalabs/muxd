// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tools

import (
	"fmt"
	"strings"

	"github.com/batalabs/muxd/internal/provider"
)

// HubDispatchRequest asks the Hub to run Prompt on another worker for the
// owner of SessionID.
type HubDispatchRequest struct {
	SessionID string
	Worker    string
	Prompt    string
	Model     string
}

// HubDispatchResult is the outcome of one dispatched turn.
type HubDispatchResult struct {
	Worker    string
	SessionID string
	Model     string
	Status    string // completed, failed, waiting_for_approval or timed_out
	Text      string
	Truncated bool
	Error     string
	AskPrompt string
}

func hubDispatchTool() ToolDef {
	return ToolDef{
		Spec: provider.ToolSpec{
			Name: "hub_dispatch",
			Description: "Hand a task to another worker on your muxd Hub. The worker starts a new session in its own workspace, " +
				"runs a full agent loop (it can edit files and run commands there) and returns its reply. " +
				"Use hub_discovery first to find workers and their models.",
			Properties: map[string]provider.ToolProp{
				"worker": {
					Type:        "string",
					Description: "Worker name or ID to hand the task to",
				},
				"prompt": {
					Type:        "string",
					Description: "Complete, self-contained instructions for the other worker's agent",
				},
				"model": {
					Type:        "string",
					Description: "Optional model ID from hub_discovery; defaults to the worker's own model",
				},
			},
			Required: []string{"worker", "prompt"},
		},
		Execute: func(input map[string]any, ctx *ToolContext) (string, error) {
			if ctx.HubDispatch == nil {
				return "", fmt.Errorf("this worker is not enrolled with a shared Hub, so it cannot hand work to other workers")
			}
			worker, _ := input["worker"].(string)
			if strings.TrimSpace(worker) == "" {
				return "", fmt.Errorf("worker is required")
			}
			prompt, _ := input["prompt"].(string)
			if strings.TrimSpace(prompt) == "" {
				return "", fmt.Errorf("prompt is required")
			}
			model, _ := input["model"].(string)
			result, err := ctx.HubDispatch(toolContext(ctx), HubDispatchRequest{
				SessionID: ctx.SessionID, Worker: worker, Prompt: prompt, Model: model,
			})
			if err != nil {
				return "", fmt.Errorf("hub dispatch: %w", err)
			}
			return formatDispatchResult(result), nil
		},
	}
}

func formatDispatchResult(r HubDispatchResult) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Worker %s, session %s", r.Worker, r.SessionID)
	if r.Model != "" {
		fmt.Fprintf(&b, ", model %s", r.Model)
	}
	fmt.Fprintf(&b, ": %s\n", r.Status)
	switch r.Status {
	case "waiting_for_approval":
		fmt.Fprintf(&b, "The remote agent is waiting for approval and was left running. The session owner can approve it by resuming session %s on %s.\n", r.SessionID, r.Worker)
		if r.AskPrompt != "" {
			fmt.Fprintf(&b, "Pending request:\n%s\n", r.AskPrompt)
		}
	case "failed", "timed_out":
		if r.Error != "" {
			fmt.Fprintf(&b, "Error: %s\n", r.Error)
		}
	}
	if r.Text != "" {
		b.WriteString("\n")
		b.WriteString(r.Text)
		if r.Truncated {
			b.WriteString("\n... (reply truncated by the Hub)")
		}
	}
	return b.String()
}
