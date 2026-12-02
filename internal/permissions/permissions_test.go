// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package permissions

import (
	"strings"
	"testing"
)

func TestNeedsApproval(t *testing.T) {
	cwd := "/project"
	input := map[string]any{"path": "main.go", "command": "go test ./..."}

	tests := []struct {
		mode string
		tool string
		want bool
	}{
		{ModeAsk, "bash", true},
		{ModeAsk, "file_read", false},
		{ModeFullAuto, "file_write", false},
		{ModeAcceptEdits, "file_write", false},
		{ModeAcceptEdits, "bash", true},

		// Side-effect tools (network, messaging, scheduling, hub dispatch,
		// custom-tool creation) must require approval in ask and accept-edits
		// mode — they are not "edit-class" tools auto-approved by accept-edits.
		{ModeAsk, "http_request", true},
		{ModeAsk, "sms_send", true},
		{ModeAsk, "sms_schedule", true},
		{ModeAsk, "schedule_task", true},
		{ModeAsk, "hub_dispatch", true},
		{ModeAsk, "tool_create", true},
		{ModeAsk, "tool_register", true},
		{ModeAcceptEdits, "http_request", true},
		{ModeAcceptEdits, "schedule_task", true},
		{ModeAcceptEdits, "tool_create", true},
		// hub_dispatch starts an agent with write tools on another worker,
		// so it is gated like bash: ask and accept-edits prompt, full-auto runs.
		{ModeAcceptEdits, "hub_dispatch", true},
		{ModeFullAuto, "hub_dispatch", false},
		{ModeAcceptEdits, "hub_discovery", false},
		{ModeFullAuto, "hub_discovery", false},
		// patch_apply has no inspectable path input, so accept-edits cannot
		// verify containment and must fall back to approval.
		{ModeAcceptEdits, "patch_apply", true},
		// full-auto runs side-effect tools without prompting.
		{ModeFullAuto, "http_request", false},

		// Read-only / control tools never require approval.
		{ModeAsk, "schedule_list", false},
		{ModeAsk, "sms_status", false},
		{ModeAsk, "hub_discovery", false},
	}
	for _, tt := range tests {
		got := NeedsApproval(tt.mode, tt.tool, cwd, input)
		if got != tt.want {
			t.Errorf("NeedsApproval(%q, %q) = %v, want %v", tt.mode, tt.tool, got, tt.want)
		}
	}
}

func TestIsSideEffectTool(t *testing.T) {
	sideEffect := []string{"http_request", "sms_send", "sms_schedule", "schedule_task", "hub_dispatch", "tool_create", "tool_register"}
	for _, name := range sideEffect {
		if !IsSideEffectTool(name) {
			t.Errorf("IsSideEffectTool(%q) = false, want true", name)
		}
	}
	notSideEffect := []string{"file_read", "grep", "schedule_list", "schedule_cancel", "sms_status", "hub_discovery", "tool_list_custom", "bash", "file_write"}
	for _, name := range notSideEffect {
		if IsSideEffectTool(name) {
			t.Errorf("IsSideEffectTool(%q) = true, want false", name)
		}
	}
}

func TestIsDeniedPath(t *testing.T) {
	if !IsDeniedPath(".env", "/project") {
		t.Error("expected .env denied")
	}
	if IsDeniedPath("main.go", "/project") {
		t.Error("expected main.go allowed")
	}
}

func TestParseApproval(t *testing.T) {
	if !ParseApproval("yes") || !ParseApproval("Y") || !ParseApproval("allow") || !ParseApproval("a") {
		t.Error("expected yes")
	}
	if ParseApproval("deny") || ParseApproval("d") || ParseApproval("no") || ParseApproval("") {
		t.Error("expected no")
	}
}

func TestFormatPrompt_hubDispatch(t *testing.T) {
	tests := []struct {
		name  string
		input map[string]any
		want  []string
		skip  string
	}{
		{name: "shows the worker and prompt", input: map[string]any{"worker": "build-box", "prompt": "run the tests"},
			want: []string{"Allow hub_dispatch?", "worker: build-box", "prompt: run the tests", "edit files and run commands"}, skip: "model:"},
		{name: "shows a chosen model", input: map[string]any{"worker": "w", "prompt": "p", "model": "hosted-1"},
			want: []string{"model: hosted-1"}},
		{name: "truncates a long prompt", input: map[string]any{"worker": "w", "prompt": strings.Repeat("x", 3000)},
			want: []string{"..."}, skip: strings.Repeat("x", 1001)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := FormatPrompt("hub_dispatch", tt.input)
			for _, want := range tt.want {
				if !strings.Contains(got, want) {
					t.Errorf("prompt missing %q:\n%s", want, got)
				}
			}
			if tt.skip != "" && strings.Contains(got, tt.skip) {
				t.Errorf("prompt should not contain %q", tt.skip)
			}
		})
	}
}
