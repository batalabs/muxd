// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"encoding/json"
	"testing"
)

func TestParseWorkerScope(t *testing.T) {
	tests := []struct {
		name       string
		json       string
		wantTools  int
		wantRepos  int
		wantTokens int
		wantCost   float64
		wantIters  int
	}{
		{
			name: "empty",
			json: "{}",
		},
		{
			name: "empty string",
			json: "",
		},
		{
			name:      "tools only",
			json:      `{"tools": ["file_read","bash","grep"]}`,
			wantTools: 3,
		},
		{
			name:      "repos only",
			json:      `{"repos": ["/home/user/muxd"]}`,
			wantRepos: 1,
		},
		{
			name:       "all fields",
			json:       `{"tools": ["file_read"], "repos": ["/repo"], "max_tokens_per_turn": 50000, "max_cost_per_day": 5.0, "max_iterations": 20}`,
			wantTools:  1,
			wantRepos:  1,
			wantTokens: 50000,
			wantCost:   5.0,
			wantIters:  20,
		},
		{
			name: "invalid json",
			json: "{broken",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			scope := ParseWorkerScope(tt.json)
			if len(scope.Tools) != tt.wantTools {
				t.Errorf("Tools = %d, want %d", len(scope.Tools), tt.wantTools)
			}
			if len(scope.Repos) != tt.wantRepos {
				t.Errorf("Repos = %d, want %d", len(scope.Repos), tt.wantRepos)
			}
			if scope.MaxTokensPerTurn != tt.wantTokens {
				t.Errorf("MaxTokensPerTurn = %d, want %d", scope.MaxTokensPerTurn, tt.wantTokens)
			}
			if scope.MaxCostPerDay != tt.wantCost {
				t.Errorf("MaxCostPerDay = %f, want %f", scope.MaxCostPerDay, tt.wantCost)
			}
			if scope.MaxIterations != tt.wantIters {
				t.Errorf("MaxIterations = %d, want %d", scope.MaxIterations, tt.wantIters)
			}
		})
	}
}

func TestIsToolAllowed(t *testing.T) {
	scope := WorkerScope{Tools: []string{"file_read", "bash", "grep"}}

	tests := []struct {
		tool string
		want bool
	}{
		{"file_read", true},
		{"bash", true},
		{"file_write", false},
		{"", false},
	}
	for _, tt := range tests {
		got := scope.IsToolAllowed(tt.tool)
		if got != tt.want {
			t.Errorf("IsToolAllowed(%q) = %v, want %v", tt.tool, got, tt.want)
		}
	}

	// Empty scope = all tools allowed
	emptyScope := WorkerScope{}
	if !emptyScope.IsToolAllowed("anything") {
		t.Error("empty scope should allow all tools")
	}
}

func TestIsPathAllowed(t *testing.T) {
	scope := WorkerScope{Repos: []string{"/home/user/muxd"}}

	tests := []struct {
		path string
		want bool
	}{
		{"/home/user/muxd", true},
		{"/home/user/muxd/internal/hub/hub.go", true},
		{"/home/user/other", false},
		{"/home/user/muxdother", false}, // prefix but not a subdirectory
	}
	for _, tt := range tests {
		got := scope.IsPathAllowed(tt.path)
		if got != tt.want {
			t.Errorf("IsPathAllowed(%q) = %v, want %v", tt.path, got, tt.want)
		}
	}

	// Empty scope = all paths allowed
	emptyScope := WorkerScope{}
	if !emptyScope.IsPathAllowed("/anywhere") {
		t.Error("empty scope should allow all paths")
	}
}

func TestParseWorkerTools(t *testing.T) {
	tools := ParseWorkerTools(`["file_read","bash","grep"]`)
	if len(tools) != 3 {
		t.Fatalf("got %d tools, want 3", len(tools))
	}
	if tools[0] != "file_read" {
		t.Errorf("tools[0] = %q, want %q", tools[0], "file_read")
	}

	// Empty
	if ParseWorkerTools("") != nil {
		t.Error("empty string should return nil")
	}
	if ParseWorkerTools("[]") != nil {
		t.Error("empty array should return nil")
	}
}

func TestParseWorkerChannels(t *testing.T) {
	channels := ParseWorkerChannels(`["slack","email"]`)
	if len(channels) != 2 {
		t.Fatalf("got %d channels, want 2", len(channels))
	}
	if channels[0] != "slack" {
		t.Errorf("channels[0] = %q, want %q", channels[0], "slack")
	}
}

func TestFilterTools(t *testing.T) {
	allTools := []string{"file_read", "file_write", "bash", "grep", "sms_send"}

	// No scope = all tools
	filtered := FilterTools(allTools, WorkerScope{})
	if len(filtered) != 5 {
		t.Error("empty scope should return all tools")
	}

	// With scope
	scope := WorkerScope{Tools: []string{"file_read", "grep"}}
	filtered = FilterTools(allTools, scope)
	if len(filtered) != 2 {
		t.Fatalf("got %d tools, want 2", len(filtered))
	}
	if filtered[0] != "file_read" || filtered[1] != "grep" {
		t.Errorf("filtered = %v, want [file_read grep]", filtered)
	}
}

func TestGuardrailError(t *testing.T) {
	err := GuardrailError{Rule: "tool_scope", Detail: "bash not allowed"}
	if err.Error() != "guardrail: tool_scope: bash not allowed" {
		t.Errorf("unexpected error string: %q", err.Error())
	}
}

func TestScopeJSONRoundTrip(t *testing.T) {
	original := WorkerScope{
		Tools:            []string{"file_read", "bash"},
		Repos:            []string{"/home/user/muxd"},
		MaxTokensPerTurn: 50000,
		MaxCostPerDay:    5.0,
		MaxIterations:    20,
	}
	data, err := json.Marshal(original)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	parsed := ParseWorkerScope(string(data))
	if len(parsed.Tools) != 2 {
		t.Errorf("Tools = %d, want 2", len(parsed.Tools))
	}
	if parsed.MaxTokensPerTurn != 50000 {
		t.Errorf("MaxTokensPerTurn = %d, want 50000", parsed.MaxTokensPerTurn)
	}
	if parsed.MaxCostPerDay != 5.0 {
		t.Errorf("MaxCostPerDay = %f, want 5.0", parsed.MaxCostPerDay)
	}
	if parsed.MaxIterations != 20 {
		t.Errorf("MaxIterations = %d, want 20", parsed.MaxIterations)
	}
}
