// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package agent

import (
	"context"
	"strings"
)

// cloneForSubAgent returns a new Service initialized with the parent's
// delegation surface: API key, model, working directory, tool config, memory,
// thinking budget, integration keys, chat mode, and git state. The sub-agent
// shares the parent's provider, MCP manager, and custom tool registry (read-
// only handles); it gets a fresh copy of disabledTools so mutations don't
// leak. The returned Service has isSubAgent=true and parentCtx set so cancel
// propagates from parent.
//
// Replaces the duplicated struct-literal initialization that used to live
// inline in SpawnSubAgent and spawnSubAgentWithActivity (audit F-024).
func (a *Service) cloneForSubAgent() *Service {
	a.mu.Lock()
	disabled := make(map[string]bool, len(a.disabledTools))
	for k, v := range a.disabledTools {
		disabled[k] = v
	}
	sub := &Service{
		apiKey:         a.apiKey,
		modelID:        a.modelID,
		prov:           a.prov,
		isSubAgent:     true,
		parentCtx:      a.runCtx,
		Cwd:            a.Cwd,
		disabledTools:  disabled,
		mcpManager:     a.mcpManager,
		memory:         a.memory,
		thinkingBudget: a.thinkingBudget,
		braveAPIKey:    a.braveAPIKey,
		textbeltAPIKey: a.textbeltAPIKey,
		customTools:    a.customTools,
		chatMode:       a.chatMode,
		gitAvailable:   a.gitAvailable,
		gitRepoRoot:    a.gitRepoRoot,
	}
	a.mu.Unlock()
	return sub
}

// SpawnSubAgent creates a sub-agent Service, runs a prompt to completion, and
// returns the concatenated text output. The sub-agent has no store (no
// persistence), no git checkpoints, and cannot use the task tool.
func (a *Service) SpawnSubAgent(description, prompt string) (string, error) {
	sub := a.cloneForSubAgent()

	var output strings.Builder
	var subErr error

	sub.Submit(prompt, func(evt Event) {
		switch evt.Kind {
		case EventDelta:
			_, _ = output.WriteString(evt.DeltaText) // strings.Builder.Write never fails
		case EventError:
			subErr = evt.Err
		}
	})

	if subErr != nil {
		return "", subErr
	}

	result := output.String()
	const maxOutput = 50 * 1024
	if len(result) > maxOutput {
		result = result[:maxOutput] + "\n... (sub-agent output truncated at 50KB)"
	}

	return result, nil
}

// describeToolActivity returns a short human-readable description of a tool call.
func describeToolActivity(toolName string, input map[string]any) string {
	getStr := func(key string) string {
		if v, ok := input[key].(string); ok {
			return v
		}
		return ""
	}
	shorten := func(s string, max int) string {
		if len(s) > max {
			return s[:max] + "..."
		}
		return s
	}
	switch toolName {
	case "file_read":
		if p := getStr("path"); p != "" {
			return "Reading " + shorten(p, 40)
		}
	case "file_write":
		if p := getStr("path"); p != "" {
			return "Writing " + shorten(p, 40)
		}
	case "file_edit":
		if p := getStr("path"); p != "" {
			return "Editing " + shorten(p, 40)
		}
	case "bash":
		if cmd := getStr("command"); cmd != "" {
			return "$ " + shorten(cmd, 50)
		}
	case "grep":
		if pat := getStr("pattern"); pat != "" {
			return "grep " + shorten(pat, 30)
		}
	case "glob":
		if pat := getStr("pattern"); pat != "" {
			return "glob " + shorten(pat, 30)
		}
	case "web_search":
		if q := getStr("query"); q != "" {
			return "Search: " + shorten(q, 40)
		}
	case "web_fetch":
		if u := getStr("url"); u != "" {
			return "Fetch " + shorten(u, 40)
		}
	case "lsp", "go_lsp":
		action := getStr("action")
		file := getStr("file")
		parts := []string{"LSP"}
		if action != "" {
			parts = append(parts, action)
		}
		if file != "" {
			parts = append(parts, shorten(file, 40))
		}
		return strings.Join(parts, " ")
	}
	return toolName
}

// spawnSubAgentWithActivity is like SpawnSubAgent but runs under ctx, so the
// pipeline's time limits and the turn's cancel stop the sub-agent and its
// tools, and reports tool activity via onActivity for pipeline progress.
// ctx is derived from the parent turn's context, so the sub-agent's model
// calls carry the turn's hosted execution grant.
func (a *Service) spawnSubAgentWithActivity(ctx context.Context, description, prompt string, onActivity func(string)) (string, error) {
	sub := a.cloneForSubAgent()

	var output strings.Builder
	var subErr error

	sub.SubmitContext(ctx, prompt, func(evt Event) {
		switch evt.Kind {
		case EventDelta:
			_, _ = output.WriteString(evt.DeltaText)
		case EventError:
			subErr = evt.Err
		case EventToolStart:
			if onActivity != nil {
				onActivity(describeToolActivity(evt.ToolName, evt.ToolInput))
			}
		}
	})

	if subErr != nil {
		return "", subErr
	}

	result := output.String()
	const maxOutput = 50 * 1024
	if len(result) > maxOutput {
		result = result[:maxOutput] + "\n... (sub-agent output truncated at 50KB)"
	}

	return result, nil
}
