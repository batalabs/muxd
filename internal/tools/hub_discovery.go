// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tools

import (
	"context"
	"fmt"
	"strings"

	"github.com/batalabs/muxd/internal/provider"
)

// HubNodeInfo describes a worker the session owner may hand work to.
type HubNodeInfo struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Status   string   `json:"status"`
	Version  string   `json:"version"`
	Platform string   `json:"platform"`
	Arch     string   `json:"arch"`
	Model    string   `json:"model"`
	Models   []string `json:"models"`
	Tools    []string `json:"tools"`
	MCPTools []string `json:"mcp_tools"`
}

// hubToolNames are offered to the model only when the worker is enrolled with
// a shared Hub, since they need that Hub to do anything.
var hubToolNames = map[string]bool{"hub_discovery": true, "hub_dispatch": true}

// IsHubTool reports whether name is a tool that needs a shared Hub.
func IsHubTool(name string) bool { return hubToolNames[name] }

func hubDiscoveryTool() ToolDef {
	return ToolDef{
		Spec: provider.ToolSpec{
			Name:        "hub_discovery",
			Description: "List the other workers on your muxd Hub that this session's owner may use, with their status, platform, models and tools. Use it before hub_dispatch.",
			Properties: map[string]provider.ToolProp{
				"action": {
					Type:        "string",
					Description: "list_workers lists the workers; worker_tools shows one worker's tools",
					Enum:        []string{"list_workers", "worker_tools"},
				},
				"worker": {
					Type:        "string",
					Description: "Worker name or ID (required for worker_tools)",
				},
			},
			Required: []string{"action"},
		},
		Execute: func(input map[string]any, ctx *ToolContext) (string, error) {
			if ctx.HubDiscovery == nil {
				return "", fmt.Errorf("this worker is not enrolled with a shared Hub, so it cannot see other workers")
			}
			action, _ := input["action"].(string)
			if action != "list_workers" && action != "worker_tools" {
				return "", fmt.Errorf("unknown action %q: use list_workers or worker_tools", action)
			}
			workers, err := ctx.HubDiscovery(toolContext(ctx), ctx.SessionID)
			if err != nil {
				return "", fmt.Errorf("hub discovery: %w", err)
			}
			if action == "list_workers" {
				return formatWorkerList(workers), nil
			}
			name, _ := input["worker"].(string)
			if name == "" {
				return "", fmt.Errorf("worker name or ID is required for worker_tools")
			}
			worker := findWorker(workers, name)
			if worker == nil {
				return "", fmt.Errorf("worker %q not found", name)
			}
			return formatWorkerTools(worker), nil
		},
	}
}

// toolContext returns the call's context, or Background for callers that
// predate ToolContext.Ctx.
func toolContext(ctx *ToolContext) context.Context {
	if ctx.Ctx != nil {
		return ctx.Ctx
	}
	return context.Background()
}

func findWorker(workers []HubNodeInfo, nameOrID string) *HubNodeInfo {
	for i := range workers {
		if workers[i].ID == nameOrID {
			return &workers[i]
		}
	}
	for i := range workers {
		if strings.EqualFold(workers[i].Name, nameOrID) {
			return &workers[i]
		}
	}
	return nil
}

func formatWorkerList(workers []HubNodeInfo) string {
	if len(workers) == 0 {
		return "No other workers are available to this session's owner."
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d worker(s) available:\n\n", len(workers))
	for _, w := range workers {
		fmt.Fprintf(&b, "  %s (id %s)\n", w.Name, w.ID)
		fmt.Fprintf(&b, "    Status:   %s\n", w.Status)
		if w.Platform != "" {
			fmt.Fprintf(&b, "    Platform: %s/%s\n", w.Platform, w.Arch)
		}
		if w.Model != "" {
			fmt.Fprintf(&b, "    Model:    %s\n", w.Model)
		}
		if len(w.Models) > 0 {
			fmt.Fprintf(&b, "    Models:   %s\n", strings.Join(w.Models, ", "))
		}
		if w.Version != "" {
			fmt.Fprintf(&b, "    Version:  %s\n", w.Version)
		}
		fmt.Fprintf(&b, "    Tools:    %d built-in", len(w.Tools))
		if len(w.MCPTools) > 0 {
			fmt.Fprintf(&b, ", %d MCP", len(w.MCPTools))
		}
		b.WriteString("\n\n")
	}
	return b.String()
}

func formatWorkerTools(worker *HubNodeInfo) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Worker: %s (%s/%s)\n\n", worker.Name, worker.Platform, worker.Arch)
	if len(worker.Tools) > 0 {
		fmt.Fprintf(&b, "Built-in tools (%d):\n", len(worker.Tools))
		for _, t := range worker.Tools {
			fmt.Fprintf(&b, "  - %s\n", t)
		}
	}
	if len(worker.MCPTools) > 0 {
		fmt.Fprintf(&b, "\nMCP tools (%d):\n", len(worker.MCPTools))
		for _, t := range worker.MCPTools {
			fmt.Fprintf(&b, "  - %s\n", t)
		}
	}
	if len(worker.Tools) == 0 && len(worker.MCPTools) == 0 {
		b.WriteString("No tool information available (the worker may be running an older version).\n")
	}
	return b.String()
}
