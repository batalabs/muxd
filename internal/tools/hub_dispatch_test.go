// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tools

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestHubDispatchTool(t *testing.T) {
	completed := func(_ context.Context, req HubDispatchRequest) (HubDispatchResult, error) {
		return HubDispatchResult{Worker: req.Worker, SessionID: "remote-1", Model: "claude-sonnet", Status: "completed", Text: "All tests pass."}, nil
	}
	tests := []struct {
		name     string
		dispatch func(context.Context, HubDispatchRequest) (HubDispatchResult, error)
		input    map[string]any
		want     []string
		wantErr  string
	}{
		{name: "explains an unenrolled worker", input: map[string]any{"worker": "a", "prompt": "p"}, wantErr: "not enrolled with a shared Hub"},
		{name: "requires a worker", dispatch: completed, input: map[string]any{"prompt": "p"}, wantErr: "worker is required"},
		{name: "requires a prompt", dispatch: completed, input: map[string]any{"worker": "a", "prompt": "  "}, wantErr: "prompt is required"},
		{name: "returns the remote reply", dispatch: completed, input: map[string]any{"worker": "build-box", "prompt": "run tests"},
			want: []string{"Worker build-box, session remote-1, model claude-sonnet: completed", "All tests pass."}},
		{name: "explains a pending approval", input: map[string]any{"worker": "a", "prompt": "p"},
			dispatch: func(context.Context, HubDispatchRequest) (HubDispatchResult, error) {
				return HubDispatchResult{Worker: "a", SessionID: "r", Status: "waiting_for_approval", AskPrompt: "Allow bash?", Text: "Working"}, nil
			},
			want: []string{"waiting for approval", "resuming session r on a", "Allow bash?", "Working"}},
		{name: "shows a timeout with partial text", input: map[string]any{"worker": "a", "prompt": "p"},
			dispatch: func(context.Context, HubDispatchRequest) (HubDispatchResult, error) {
				return HubDispatchResult{Worker: "a", SessionID: "r", Status: "timed_out", Error: "did not finish", Text: "partial", Truncated: true}, nil
			},
			want: []string{"timed_out", "Error: did not finish", "partial", "truncated by the Hub"}},
		{name: "wraps Hub refusals", input: map[string]any{"worker": "a", "prompt": "p"},
			dispatch: func(context.Context, HubDispatchRequest) (HubDispatchResult, error) {
				return HubDispatchResult{}, errors.New("Worker a is offline")
			},
			wantErr: "hub dispatch: Worker a is offline"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := hubDispatchTool().Execute(tt.input, &ToolContext{HubDispatch: tt.dispatch, SessionID: "s-1"})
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

func TestHubDispatchTool_passesRequest(t *testing.T) {
	var got HubDispatchRequest
	toolCtx := &ToolContext{SessionID: "session-42", HubDispatch: func(_ context.Context, req HubDispatchRequest) (HubDispatchResult, error) {
		got = req
		return HubDispatchResult{Status: "completed"}, nil
	}}
	input := map[string]any{"worker": "build-box", "prompt": "run tests", "model": "hosted-1"}
	if _, err := hubDispatchTool().Execute(input, toolCtx); err != nil {
		t.Fatal(err)
	}
	want := HubDispatchRequest{SessionID: "session-42", Worker: "build-box", Prompt: "run tests", Model: "hosted-1"}
	if got != want {
		t.Fatalf("request = %+v, want %+v", got, want)
	}
}
