// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tools

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestHubDiscoveryTool(t *testing.T) {
	workers := []HubNodeInfo{
		{ID: "w-1", Name: "build-box", Status: "online", Platform: "linux", Arch: "amd64", Model: "claude-sonnet",
			Models: []string{"claude-sonnet", "hosted-1"}, Tools: []string{"bash", "file_read"}, MCPTools: []string{"mcp__gh__issues"}},
		{ID: "w-2", Name: "Laptop", Status: "offline", Platform: "darwin", Arch: "arm64"},
	}
	list := func(context.Context, string) ([]HubNodeInfo, error) { return workers, nil }
	tests := []struct {
		name     string
		discover func(context.Context, string) ([]HubNodeInfo, error)
		input    map[string]any
		want     []string
		wantErr  string
	}{
		{name: "explains an unenrolled worker", input: map[string]any{"action": "list_workers"}, wantErr: "not enrolled with a shared Hub"},
		{name: "lists workers with models", discover: list, input: map[string]any{"action": "list_workers"},
			want: []string{"2 worker(s)", "build-box (id w-1)", "linux/amd64", "claude-sonnet, hosted-1", "1 MCP", "Laptop", "offline"}},
		{name: "reports no workers", discover: func(context.Context, string) ([]HubNodeInfo, error) { return nil, nil },
			input: map[string]any{"action": "list_workers"}, want: []string{"No other workers"}},
		{name: "shows one worker's tools by name", discover: list, input: map[string]any{"action": "worker_tools", "worker": "BUILD-BOX"},
			want: []string{"Worker: build-box", "- bash", "- mcp__gh__issues"}},
		{name: "shows one worker's tools by ID", discover: list, input: map[string]any{"action": "worker_tools", "worker": "w-2"},
			want: []string{"Worker: Laptop", "No tool information"}},
		{name: "requires a worker for worker_tools", discover: list, input: map[string]any{"action": "worker_tools"}, wantErr: "required"},
		{name: "rejects an unknown worker", discover: list, input: map[string]any{"action": "worker_tools", "worker": "nope"}, wantErr: "not found"},
		{name: "rejects an unknown action", discover: list, input: map[string]any{"action": "list_nodes"}, wantErr: "unknown action"},
		{name: "wraps Hub errors", discover: func(context.Context, string) ([]HubNodeInfo, error) { return nil, errors.New("Hub refused") },
			input: map[string]any{"action": "list_workers"}, wantErr: "hub discovery: Hub refused"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := hubDiscoveryTool().Execute(tt.input, &ToolContext{HubDiscovery: tt.discover, SessionID: "s-1"})
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range tt.want {
				if !strings.Contains(got, want) {
					t.Errorf("output missing %q:\n%s", want, got)
				}
			}
		})
	}
}

func TestHubDiscoveryTool_passesSessionAndContext(t *testing.T) {
	type key struct{}
	ctx := context.WithValue(context.Background(), key{}, "turn")
	var gotSession string
	var gotCtx context.Context
	toolCtx := &ToolContext{Ctx: ctx, SessionID: "session-42", HubDiscovery: func(c context.Context, id string) ([]HubNodeInfo, error) {
		gotCtx, gotSession = c, id
		return nil, nil
	}}
	if _, err := hubDiscoveryTool().Execute(map[string]any{"action": "list_workers"}, toolCtx); err != nil {
		t.Fatal(err)
	}
	if gotSession != "session-42" || gotCtx.Value(key{}) != "turn" {
		t.Fatalf("session %q, ctx value %v", gotSession, gotCtx.Value(key{}))
	}
}

func TestIsHubTool(t *testing.T) {
	for name, want := range map[string]bool{"hub_discovery": true, "hub_dispatch": true, "bash": false, "task": false} {
		if got := IsHubTool(name); got != want {
			t.Errorf("IsHubTool(%q) = %v, want %v", name, got, want)
		}
	}
}
