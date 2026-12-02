// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"encoding/json"
	"fmt"
)

// ParseWorkerScope parses the JSON scope string into a WorkerScope.
func ParseWorkerScope(scopeJSON string) WorkerScope {
	var scope WorkerScope
	if scopeJSON == "" || scopeJSON == "{}" {
		return scope
	}
	_ = json.Unmarshal([]byte(scopeJSON), &scope)
	return scope
}

// ParseWorkerTools parses the JSON tool_scope string into a string slice.
func ParseWorkerTools(toolScopeJSON string) []string {
	if toolScopeJSON == "" || toolScopeJSON == "[]" {
		return nil
	}
	var tools []string
	_ = json.Unmarshal([]byte(toolScopeJSON), &tools)
	return tools
}

// ParseWorkerChannels parses the JSON channels string into a string slice.
func ParseWorkerChannels(channelsJSON string) []string {
	if channelsJSON == "" || channelsJSON == "[]" {
		return nil
	}
	var channels []string
	_ = json.Unmarshal([]byte(channelsJSON), &channels)
	return channels
}

// IsToolAllowed checks if a tool name is within the worker's tool scope.
// Returns true if the scope is empty (all tools allowed) or the tool is listed.
func (s WorkerScope) IsToolAllowed(toolName string) bool {
	if len(s.Tools) == 0 {
		return true // no restriction
	}
	for _, t := range s.Tools {
		if t == toolName {
			return true
		}
	}
	return false
}

// IsPathAllowed checks if a file path is within the worker's repo scope.
// Returns true if the scope is empty (all paths allowed).
func (s WorkerScope) IsPathAllowed(path string) bool {
	if len(s.Repos) == 0 {
		return true // no restriction
	}
	for _, repo := range s.Repos {
		if path == repo || len(path) > len(repo) && path[:len(repo)+1] == repo+"/" {
			return true
		}
	}
	return false
}

// TokenLimit returns the max tokens per turn, or 0 for unlimited.
func (s WorkerScope) TokenLimit() int {
	return s.MaxTokensPerTurn
}

// CostLimitPerDay returns the max cost per day in USD, or 0 for unlimited.
func (s WorkerScope) CostLimitPerDay() float64 {
	return s.MaxCostPerDay
}

// IterationLimit returns the max agent loop iterations, or 0 for unlimited.
func (s WorkerScope) IterationLimit() int {
	return s.MaxIterations
}

// GuardrailError is returned when a worker action is blocked by scope rules.
type GuardrailError struct {
	Rule   string // which guardrail was violated
	Detail string // what was blocked
}

func (e GuardrailError) Error() string {
	return fmt.Sprintf("guardrail: %s: %s", e.Rule, e.Detail)
}

// FilterTools returns only the tools that are allowed by the worker's scope.
// If scope is empty, returns allTools unchanged.
func FilterTools(allTools []string, scope WorkerScope) []string {
	if len(scope.Tools) == 0 {
		return allTools
	}
	allowed := make(map[string]bool)
	for _, t := range scope.Tools {
		allowed[t] = true
	}
	var filtered []string
	for _, t := range allTools {
		if allowed[t] {
			filtered = append(filtered, t)
		}
	}
	return filtered
}
