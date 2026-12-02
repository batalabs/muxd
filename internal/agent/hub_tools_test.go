// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package agent

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/batalabs/muxd/internal/config"
	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/tools"
)

func stubHubDiscovery(context.Context, string) ([]tools.HubNodeInfo, error) { return nil, nil }

func stubHubDispatch(context.Context, tools.HubDispatchRequest) (tools.HubDispatchResult, error) {
	return tools.HubDispatchResult{Status: "completed"}, nil
}

func TestBuildTurnRequest_hubToolsOnlyWhenWired(t *testing.T) {
	tests := []struct {
		name         string
		discover     func(context.Context, string) ([]tools.HubNodeInfo, error)
		dispatch     func(context.Context, tools.HubDispatchRequest) (tools.HubDispatchResult, error)
		wantDiscover bool
		wantDispatch bool
	}{
		{name: "hides both tools and the prompt line when unwired"},
		{name: "offers both tools and the prompt line when wired", discover: stubHubDiscovery, dispatch: stubHubDispatch,
			wantDiscover: true, wantDispatch: true},
		{name: "offers only the wired tool", discover: stubHubDiscovery, wantDiscover: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := &Service{session: &domain.Session{ID: "session-1"}, hubDiscovery: tt.discover, hubDispatch: tt.dispatch}
			cwd := t.TempDir()
			svc.mu.Lock()
			toolCtx := svc.newToolContext(context.Background(), cwd, nil, nil)
			svc.mu.Unlock()
			specs, system := svc.buildTurnRequest(cwd, nil, nil, toolCtx)
			names := map[string]bool{}
			for _, spec := range specs {
				names[spec.Name] = true
			}
			if names["hub_discovery"] != tt.wantDiscover || names["hub_dispatch"] != tt.wantDispatch {
				t.Fatalf("hub_discovery offered=%v hub_dispatch offered=%v", names["hub_discovery"], names["hub_dispatch"])
			}
			if !names["file_read"] {
				t.Fatal("filtering dropped unrelated tools")
			}
			if got := strings.Contains(system, "Hand tasks to other workers"); got != tt.wantDispatch {
				t.Errorf("system prompt mentions dispatch = %v, want %v", got, tt.wantDispatch)
			}
			if strings.Contains(system, "remote nodes") {
				t.Error("system prompt still says nodes")
			}
		})
	}
}

func TestNewToolContext_passesSessionID(t *testing.T) {
	tests := []struct {
		name    string
		session *domain.Session
		want    string
	}{
		{name: "uses the agent's session", session: &domain.Session{ID: "session-7"}, want: "session-7"},
		{name: "is empty before a session exists"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := &Service{session: tt.session, hubDispatch: stubHubDispatch}
			svc.mu.Lock()
			toolCtx := svc.newToolContext(context.Background(), t.TempDir(), nil, nil)
			svc.mu.Unlock()
			if toolCtx.SessionID != tt.want {
				t.Fatalf("SessionID = %q, want %q", toolCtx.SessionID, tt.want)
			}
		})
	}
}

func TestRunTool_hubDispatchPermission(t *testing.T) {
	tests := []struct {
		name     string
		mode     string
		answer   string
		wantAsk  bool
		wantSent bool
	}{
		{name: "ask mode asks and honours a denial", mode: "ask", answer: "deny", wantAsk: true},
		{name: "ask mode runs after approval", mode: "ask", answer: "allow", wantAsk: true, wantSent: true},
		{name: "accept-edits mode still asks", mode: "accept-edits", answer: "deny", wantAsk: true},
		{name: "full-auto mode runs without asking", mode: "full-auto", wantSent: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var sent tools.HubDispatchRequest
			svc := &Service{session: &domain.Session{ID: "session-9"}, prefs: config.Preferences{PermissionsMode: tt.mode},
				hubDispatch: func(_ context.Context, req tools.HubDispatchRequest) (tools.HubDispatchResult, error) {
					sent = req
					return tools.HubDispatchResult{Worker: req.Worker, Status: "completed", Text: "ok"}, nil
				}}
			svc.mu.Lock()
			toolCtx := svc.newToolContext(context.Background(), t.TempDir(), nil, nil)
			svc.mu.Unlock()
			call := domain.ContentBlock{Type: "tool_use", ToolUseID: "t1", ToolName: "hub_dispatch",
				ToolInput: map[string]any{"worker": "build-box", "prompt": "run the tests"}}
			var asked string
			var result string
			runWithTimeout(t, 10*time.Second, func() {
				result, _ = svc.runTool(call, toolCtx, toolCtx.Cwd, func(e Event) {
					if e.Kind == EventAskUser {
						asked = e.AskPrompt
						e.AskResponse <- tt.answer
					}
				})
			})
			if (asked != "") != tt.wantAsk {
				t.Fatalf("asked = %q, want ask %v", asked, tt.wantAsk)
			}
			if tt.wantAsk && (!strings.Contains(asked, "worker: build-box") || !strings.Contains(asked, "prompt: run the tests")) {
				t.Errorf("approval prompt does not show the target and prompt:\n%s", asked)
			}
			if (sent.Worker != "") != tt.wantSent {
				t.Fatalf("dispatched = %+v, want sent %v (result %q)", sent, tt.wantSent, result)
			}
			if tt.wantSent && sent.SessionID != "session-9" {
				t.Errorf("dispatch carried session %q", sent.SessionID)
			}
		})
	}
}
