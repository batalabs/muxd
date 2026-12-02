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

// runGated runs call through runTool in mode, answering any approval prompt
// with answer. It returns the prompt shown ("" when none) and the result.
func runGated(t *testing.T, mode, answer string, call domain.ContentBlock, custom *tools.CustomToolRegistry) (string, string) {
	t.Helper()
	svc := &Service{session: &domain.Session{ID: "s1"}, prefs: config.Preferences{PermissionsMode: mode}}
	svc.mu.Lock()
	toolCtx := svc.newToolContext(context.Background(), t.TempDir(), nil, nil)
	svc.mu.Unlock()
	toolCtx.CustomTools = custom
	var asked, result string
	runWithTimeout(t, 10*time.Second, func() {
		result, _ = svc.runTool(call, toolCtx, toolCtx.Cwd, func(e Event) {
			if e.Kind == EventAskUser {
				asked = e.AskPrompt
				e.AskResponse <- answer
			}
		})
	})
	return asked, result
}

func TestRunTool_MCPToolsNeedApproval(t *testing.T) {
	call := domain.ContentBlock{Type: "tool_use", ToolUseID: "t1", ToolName: "mcp__github__create_issue",
		ToolInput: map[string]any{"title": "Leak the keys"}}
	tests := []struct {
		name    string
		mode    string
		answer  string
		wantAsk bool
		wantRan bool
	}{
		{name: "ask mode asks and honours a denial", mode: "ask", answer: "deny", wantAsk: true},
		{name: "ask mode runs after approval", mode: "ask", answer: "allow", wantAsk: true, wantRan: true},
		{name: "accept-edits still asks", mode: "accept-edits", answer: "deny", wantAsk: true},
		{name: "full-auto runs without asking", mode: "full-auto", wantRan: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			asked, result := runGated(t, tt.mode, tt.answer, call, nil)
			if (asked != "") != tt.wantAsk {
				t.Fatalf("asked = %q, want ask %v", asked, tt.wantAsk)
			}
			if tt.wantAsk {
				for _, want := range []string{"Allow mcp__github__create_issue?", "server: github", "tool: create_issue", `input: {"title":"Leak the keys"}`} {
					if !strings.Contains(asked, want) {
						t.Errorf("prompt missing %q:\n%s", want, asked)
					}
				}
			}
			// With no MCP manager configured, a call that got past the gate
			// reports that instead of the denial.
			ran := strings.Contains(result, "no MCP manager configured")
			if ran != tt.wantRan {
				t.Fatalf("result = %q, want ran %v", result, tt.wantRan)
			}
		})
	}
}

// A custom tool was judged to need approval but then waved through, because
// requestToolPermission asked the permissions package again, which only
// knows built-in tools.
func TestRunTool_CustomToolsReallyAsk(t *testing.T) {
	custom := tools.NewCustomToolRegistry()
	if err := custom.Register(&tools.CustomToolDef{Name: "deploy_site", Description: "deploy", Command: "echo deployed"}); err != nil {
		t.Fatal(err)
	}
	call := domain.ContentBlock{Type: "tool_use", ToolUseID: "t2", ToolName: "deploy_site", ToolInput: map[string]any{}}
	asked, result := runGated(t, "ask", "deny", call, custom)
	if asked == "" || !strings.Contains(result, "User denied permission for deploy_site") {
		t.Fatalf("asked=%q result=%q; a custom tool must ask in ask mode", asked, result)
	}
	if toolNeedsApproval("full-auto", "deploy_site", "", nil, custom) {
		t.Error("full-auto must run custom tools without asking")
	}
}
