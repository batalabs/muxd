// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package daemon

import (
	"context"
	"sync"
	"testing"

	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/provider"
	"github.com/batalabs/muxd/internal/tools"
)

// toolRecordingProvider records the tool names offered to the model.
type toolRecordingProvider struct {
	mu    sync.Mutex
	tools map[string]bool
}

func (*toolRecordingProvider) Name() string { return "stub-recorder" }
func (*toolRecordingProvider) FetchModels(string) ([]domain.APIModelInfo, error) {
	return nil, nil
}
func (p *toolRecordingProvider) StreamMessage(
	_ context.Context, _, _ string,
	_ []domain.TranscriptMessage, specs []provider.ToolSpec, _ string,
	_ provider.StreamCallbacks,
) ([]domain.ContentBlock, string, provider.Usage, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(specs) == 0 {
		return []domain.ContentBlock{{Type: "text", Text: "title"}}, "end_turn", provider.Usage{}, nil // auxiliary call, e.g. auto-title
	}
	p.tools = map[string]bool{}
	for _, s := range specs {
		p.tools[s.Name] = true
	}
	return []domain.ContentBlock{{Type: "text", Text: "ok"}}, "end_turn", provider.Usage{}, nil
}

func TestServer_ExecuteScheduledAgentTask_keepsDisabledTools(t *testing.T) {
	srv, _ := newTestServer(t)
	rec := &toolRecordingProvider{}
	srv.provider = rec
	srv.SetAgentFactory(stubAgentFactory())
	if err := srv.prefs.Set("tools.disabled", "bash"); err != nil {
		t.Fatal(err)
	}

	call := tools.ScheduledToolCall{
		ID:        "job-1",
		ToolName:  tools.AgentTaskToolName,
		ToolInput: map[string]any{"prompt": "do the scheduled thing"},
	}
	if _, isErr, err := srv.executeScheduledAgentTask(call); isErr || err != nil {
		t.Fatalf("executeScheduledAgentTask: isErr=%v err=%v", isErr, err)
	}

	rec.mu.Lock()
	defer rec.mu.Unlock()
	if rec.tools == nil {
		t.Fatal("provider was never called")
	}
	tests := []struct {
		name string
		tool string
	}{
		{"user-disabled tool stays disabled", "bash"},
		{"ask_user is disabled headless", "ask_user"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if rec.tools[tc.tool] {
				t.Fatalf("scheduled agent task was offered %q", tc.tool)
			}
		})
	}
}
