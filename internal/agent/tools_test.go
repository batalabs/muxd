// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/tools"
)

func TestIsWriteTool(t *testing.T) {
	tests := []struct {
		name string
		want bool
	}{
		{"file_write", true},
		{"file_edit", true},
		{"bash", true},
		{"patch_apply", true},
		{"file_read", false},
		{"grep", false},
		{"list_files", false},
		{"ask_user", false},
		{"", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isWriteTool(tt.name); got != tt.want {
				t.Errorf("isWriteTool(%q) = %v, want %v", tt.name, got, tt.want)
			}
		})
	}
}

func TestExecuteToolCall_disabledTool(t *testing.T) {
	call := domain.ContentBlock{
		Type:      "tool_use",
		ToolUseID: "tu_1",
		ToolName:  "bash",
		ToolInput: map[string]any{"command": "echo hi"},
	}
	ctx := &tools.ToolContext{
		Disabled: map[string]bool{"bash": true},
	}
	result, isError := ExecuteToolCall(call, ctx)
	if !isError {
		t.Fatal("expected isError=true for disabled tool")
	}
	if result != "Tool bash is disabled by user config." {
		t.Errorf("unexpected result: %s", result)
	}
}

func TestExecuteToolCall_planModeBlocksWriteTools(t *testing.T) {
	planMode := true
	call := domain.ContentBlock{
		Type:      "tool_use",
		ToolUseID: "tu_1",
		ToolName:  "file_write",
		ToolInput: map[string]any{"path": "/tmp/x", "content": "y"},
	}
	ctx := &tools.ToolContext{
		PlanMode: &planMode,
	}
	result, isError := ExecuteToolCall(call, ctx)
	if !isError {
		t.Fatal("expected isError=true for write tool in plan mode")
	}
	if result == "" {
		t.Fatal("expected non-empty error result")
	}
}

// TestExecuteToolCall_deniedPathBlocked verifies the non-interactive deny check
// is enforced inside ExecuteToolCall itself, so the parallel/headless execution
// path (which never calls runTool) cannot write to a protected path.
func TestExecuteToolCall_deniedPathBlocked(t *testing.T) {
	tmp := t.TempDir()
	call := domain.ContentBlock{
		Type:      "tool_use",
		ToolUseID: "tu_deny",
		ToolName:  "file_write",
		ToolInput: map[string]any{"path": ".env", "content": "SECRET=1"},
	}
	ctx := &tools.ToolContext{Cwd: tmp}
	result, isError := ExecuteToolCall(call, ctx)
	if !isError {
		t.Fatal("expected isError=true for write to denied path .env")
	}
	if !strings.Contains(result, "Blocked") {
		t.Errorf("expected a Blocked message, got: %s", result)
	}
	// The file must not have been created.
	if _, err := os.Stat(filepath.Join(tmp, ".env")); !os.IsNotExist(err) {
		t.Errorf("denied write should not have created the file (stat err=%v)", err)
	}
}

func TestExecuteToolCall_invalidMCPTool(t *testing.T) {
	call := domain.ContentBlock{
		Type:      "tool_use",
		ToolUseID: "tu_mcp",
		ToolName:  "mcp__server__tool",
		ToolInput: map[string]any{},
	}
	// No MCP manager configured
	result, isError := ExecuteToolCall(call, nil)
	if !isError {
		t.Fatal("expected isError=true for MCP tool with no manager")
	}
	if result == "" {
		t.Fatal("expected non-empty error result")
	}
}

func TestExecuteToolCall_unknownTool(t *testing.T) {
	call := domain.ContentBlock{
		Type:      "tool_use",
		ToolUseID: "tu_1",
		ToolName:  "nonexistent_tool",
		ToolInput: map[string]any{},
	}
	result, isError := ExecuteToolCall(call, nil)
	if !isError {
		t.Fatal("expected isError=true for unknown tool")
	}
	if !strings.Contains(result, "Unknown tool") {
		t.Fatalf("expected 'Unknown tool' in result, got: %s", result)
	}
}

func TestExecuteToolCall_fileReadMissing(t *testing.T) {
	call := domain.ContentBlock{
		Type:      "tool_use",
		ToolUseID: "tu_2",
		ToolName:  "file_read",
		ToolInput: map[string]any{"path": "/nonexistent/path/to/file.txt"},
	}
	result, isError := ExecuteToolCall(call, nil)
	if !isError {
		t.Fatal("expected isError=true for missing file")
	}
	if result == "" {
		t.Fatal("expected non-empty error result")
	}
}

func TestExecuteToolCall_listFiles(t *testing.T) {
	call := domain.ContentBlock{
		Type:      "tool_use",
		ToolUseID: "tu_3",
		ToolName:  "list_files",
		ToolInput: map[string]any{"path": "."},
	}
	result, isError := ExecuteToolCall(call, nil)
	if isError {
		t.Fatalf("unexpected error: %s", result)
	}
	if result == "" {
		t.Fatal("expected non-empty result")
	}
}
