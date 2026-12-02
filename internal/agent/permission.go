// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package agent

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/mcp"
	"github.com/batalabs/muxd/internal/permissions"
)

// maxMCPPromptInput caps the tool input shown in an MCP approval prompt.
const maxMCPPromptInput = 500

// mcpPermissionPrompt is the approval prompt for an MCP tool: which server
// and tool, and the input it would receive. muxd cannot tell what an MCP
// tool does, so the user sees the call itself.
func mcpPermissionPrompt(name string, input map[string]any) string {
	var b strings.Builder
	fmt.Fprintf(&b, "[Permission required] Allow %s?\n", name)
	if server, tool, ok := mcp.ParseNamespacedName(name); ok {
		fmt.Fprintf(&b, "  server: %s\n  tool: %s\n", server, tool)
	}
	if len(input) > 0 {
		if data, err := json.Marshal(input); err == nil {
			text := string(data)
			if len(text) > maxMCPPromptInput {
				text = text[:maxMCPPromptInput] + "…"
			}
			fmt.Fprintf(&b, "  input: %s\n", text)
		}
	}
	b.WriteString("\nReply allow/deny. Shortcuts: a = allow, d = deny.")
	return b.String()
}

// permissionLooseness orders modes from asking most to asking least.
var permissionLooseness = map[string]int{permissions.ModeAsk: 0, permissions.ModeAcceptEdits: 1, permissions.ModeFullAuto: 2}

// permissionMode is the effective mode: the saved mode, loosened by this
// session's override when one is set. An override never tightens it.
func (a *Service) permissionMode() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	mode := permissions.NormalizeMode(a.prefs.PermissionsMode)
	if a.sessionPermissionMode != "" && permissionLooseness[a.sessionPermissionMode] > permissionLooseness[mode] {
		return a.sessionPermissionMode
	}
	return mode
}

// SetSessionPermissionMode loosens this session's mode to accept-edits or
// full-auto without changing the saved mode, or clears the override with "".
// It lasts while the worker keeps the session's agent; every other session
// keeps the saved mode. On a shared Hub, the Hub decides who may ask for
// full-auto.
func (a *Service) SetSessionPermissionMode(mode string) error {
	switch mode {
	case "", permissions.ModeAcceptEdits, permissions.ModeFullAuto:
	default:
		return fmt.Errorf("session permission mode must be accept-edits, full-auto or empty, not %q", mode)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.sessionPermissionMode = mode
	return nil
}

// SessionPermissionMode returns this session's override, or "" for none.
func (a *Service) SessionPermissionMode() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.sessionPermissionMode
}

// headless is true when the agent should not block for user input (workers, no TUI).
func (a *Service) headless() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.disabledTools["ask_user"]
}

// requestToolPermission asks the user to approve a tool call. The caller has
// already decided the call needs approval (toolNeedsApproval, which also
// covers custom and MCP tools); asking the permissions package again here
// would wave those through, as it only knows the built-in tools.
func (a *Service) requestToolPermission(b domain.ContentBlock, cwd string, onEvent EventFunc) (allowed bool) {
	if permissions.IsDenied(b.ToolName, cwd, b.ToolInput) {
		return false
	}
	if a.headless() {
		return false
	}

	prompt := permissions.FormatPrompt(b.ToolName, b.ToolInput)
	if mcp.IsMCPTool(b.ToolName) {
		prompt = mcpPermissionPrompt(b.ToolName, b.ToolInput)
	}
	respCh := make(chan string, 1)
	onEvent(Event{
		Kind:        EventAskUser,
		AskPrompt:   prompt,
		AskResponse: respCh,
	})

	for {
		a.mu.Lock()
		canceled := a.canceled
		a.mu.Unlock()
		if canceled {
			return false
		}
		select {
		case answer := <-respCh:
			return permissions.ParseApproval(answer)
		case <-time.After(100 * time.Millisecond):
		}
	}
}
