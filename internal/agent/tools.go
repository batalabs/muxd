// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package agent

import (
	"context"
	"fmt"

	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/mcp"
	"github.com/batalabs/muxd/internal/permissions"
	"github.com/batalabs/muxd/internal/tools"
)

// ExecuteToolCall runs a tool_use block and returns the result and error flag.
func ExecuteToolCall(call domain.ContentBlock, ctx *tools.ToolContext) (string, bool) {
	if ctx != nil && ctx.Disabled != nil && ctx.Disabled[call.ToolName] {
		return fmt.Sprintf("Tool %s is disabled by user config.", call.ToolName), true
	}

	// Hard deny check enforced on every execution path (sequential and
	// parallel/headless). This is a non-interactive block for sensitive
	// targets that no mode — not even full-auto — may bypass.
	cwd := ""
	if ctx != nil {
		cwd = ctx.Cwd
	}
	if permissions.IsDenied(call.ToolName, cwd, call.ToolInput) {
		return "Blocked: operation targets a protected path or sensitive resource.", true
	}

	// Route MCP tools to the MCP manager.
	if mcp.IsMCPTool(call.ToolName) {
		if ctx == nil || ctx.MCP == nil {
			return fmt.Sprintf("MCP tool %s called but no MCP manager configured", call.ToolName), true
		}
		server, toolName, ok := mcp.ParseNamespacedName(call.ToolName)
		if !ok {
			return fmt.Sprintf("Invalid MCP tool name: %s", call.ToolName), true
		}
		return ctx.MCP.CallTool(context.Background(), server, toolName, call.ToolInput)
	}

	planMode := false
	if ctx != nil && ctx.PlanMode != nil {
		planMode = *ctx.PlanMode
	}

	// Block built-in write tools in plan mode before looking them up.
	if planMode && isWriteTool(call.ToolName) {
		return fmt.Sprintf("Tool %s is disabled in plan mode. Use plan_exit to re-enable write tools.", call.ToolName), true
	}

	// Look up the tool, checking built-ins first then custom tools.
	var customRegistry *tools.CustomToolRegistry
	if ctx != nil {
		customRegistry = ctx.CustomTools
	}
	tool := tools.FindToolWithCustom(call.ToolName, customRegistry)
	if tool == nil {
		return fmt.Sprintf("Unknown tool: %s", call.ToolName), true
	}

	// Custom tools execute shell commands; block them when bash is disabled.
	if _, isBuiltin := tools.FindTool(call.ToolName); !isBuiltin {
		if ctx != nil && ctx.Disabled != nil && ctx.Disabled["bash"] {
			return fmt.Sprintf("Tool %s is disabled because bash execution is disabled.", call.ToolName), true
		}
	}

	result, err := tool.Execute(call.ToolInput, ctx)
	if err != nil {
		return err.Error(), true
	}
	return result, false
}

// isWriteTool checks if a tool name is a write tool (for plan mode error messages).
func isWriteTool(name string) bool {
	switch name {
	case "file_write", "file_edit", "bash", "patch_apply", "bash_background":
		return true
	}
	return false
}

// isCustomTool reports whether name resolves to a user-defined custom tool
// (which executes arbitrary shell commands) rather than a built-in or MCP tool.
func isCustomTool(name string, custom *tools.CustomToolRegistry) bool {
	if custom == nil {
		return false
	}
	if _, isBuiltin := tools.FindTool(name); isBuiltin {
		return false
	}
	if mcp.IsMCPTool(name) {
		return false
	}
	return custom.Find(name) != nil
}

// toolNeedsApproval reports whether a tool call must prompt for user approval,
// accounting for custom tools (arbitrary shell) in addition to the built-in
// write and side-effect tools that permissions.NeedsApproval covers.
func toolNeedsApproval(permMode, name, cwd string, input map[string]any, custom *tools.CustomToolRegistry) bool {
	if permissions.NeedsApproval(permMode, name, cwd, input) {
		return true
	}
	if isCustomTool(name, custom) || mcp.IsMCPTool(name) {
		// Custom tools run arbitrary shell, and an MCP tool can do anything
		// its server allows; muxd cannot tell which are harmless, so they
		// prompt in every mode except full-auto, like bash.
		return permissions.NormalizeMode(permMode) != permissions.ModeFullAuto
	}
	return false
}

// runTool executes a tool after permission checks and user approval when required.
// The non-interactive deny check is enforced inside ExecuteToolCall, so it
// applies on the parallel/headless path too; here we add the interactive
// approval prompt for gated tools.
func (a *Service) runTool(b domain.ContentBlock, toolCtx *tools.ToolContext, cwd string, onEvent EventFunc) (string, bool) {
	var custom *tools.CustomToolRegistry
	if toolCtx != nil {
		custom = toolCtx.CustomTools
	}
	if toolNeedsApproval(a.permissionMode(), b.ToolName, cwd, b.ToolInput, custom) {
		if !a.requestToolPermission(b, cwd, onEvent) {
			return "User denied permission for " + b.ToolName + ".", true
		}
	}
	return ExecuteToolCall(b, toolCtx)
}
