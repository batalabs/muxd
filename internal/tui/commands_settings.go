// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/batalabs/muxd/internal/config"
	"github.com/batalabs/muxd/internal/mcp"
	"github.com/batalabs/muxd/internal/permissions"
	"github.com/batalabs/muxd/internal/tools"
)

func (m Model) handleToolsCommand(args []string) (tea.Model, tea.Cmd) {
	sub := "list"
	if len(args) > 0 {
		sub = strings.ToLower(strings.TrimSpace(args[0]))
	}
	disabled := m.Prefs.DisabledToolsSet()
	toolNames := tools.ToolNames()
	// Merge MCP tool names into the list.
	if len(m.mcpToolNames) > 0 {
		toolNames = append(toolNames, m.mcpToolNames...)
		sort.Strings(toolNames)
	}

	switch sub {
	case "list":
		m.toolPicker = NewToolPicker(toolNames, disabled)
		return m, nil

	case "profile":
		if len(args) < 2 {
			return m, PrintToScrollback(m.renderError("Usage: /tools profile <safe|coder|research>"))
		}
		profile := strings.ToLower(strings.TrimSpace(args[1]))
		if profile != "safe" && profile != "coder" && profile != "research" {
			return m, PrintToScrollback(m.renderError("Unknown profile: " + profile))
		}
		disabled = tools.ToolProfileDisabledSet(profile)
		syncCmd := m.applyDisabledToolsSetting(disabled)
		return m, tea.Batch(syncCmd, PrintToScrollback(WelcomeStyle.Render("Applied tools profile: "+profile)))

	case "enable", "disable", "toggle":
		if len(args) < 2 {
			return m, PrintToScrollback(m.renderError("Usage: /tools " + sub + " <tool_name>"))
		}
		name := tools.NormalizeToolName(args[1])
		// Accept both built-in tools and MCP tools.
		_, isBuiltin := tools.FindTool(name)
		isMCP := mcp.IsMCPTool(name)
		if !isBuiltin && !isMCP {
			return m, PrintToScrollback(m.renderError("Unknown tool: " + name))
		}
		switch sub {
		case "enable":
			delete(disabled, name)
		case "disable":
			disabled[name] = true
		case "toggle":
			if disabled[name] {
				delete(disabled, name)
			} else {
				disabled[name] = true
			}
		}

		syncCmd := m.applyDisabledToolsSetting(disabled)
		status := "enabled"
		if disabled[name] {
			status = "disabled"
		}
		return m, tea.Batch(syncCmd, PrintToScrollback(WelcomeStyle.Render(fmt.Sprintf("Tool %s is now %s.", name, status))))

	default:
		return m, PrintToScrollback(m.renderError("Usage: /tools [list|enable <name>|disable <name>|toggle <name>|profile <safe|coder|research>]"))
	}
}

// handleConfigCommand opens the config picker or runs a config action.
func (m Model) handleConfigCommand(parts []string) (tea.Model, tea.Cmd) {
	if len(parts) == 1 {
		m.configPicker = NewConfigPicker(m.Prefs)
		return m, nil
	}
	if len(parts) == 2 {
		sub := strings.ToLower(strings.TrimSpace(parts[1]))
		switch sub {
		case "models", "tools", "messaging", "theme":
			m.configPicker = NewConfigPickerAtGroup(m.Prefs, sub)
			return m, nil
		}
	}
	result, err := config.ExecuteConfigAction(&m.Prefs, parts[1:])
	if err != nil {
		return m, PrintToScrollback(m.renderError(err.Error()))
	}
	// After a successful "set" or "unset", propagate runtime changes
	var syncCmd tea.Cmd
	switch sub := strings.ToLower(parts[1]); {
	case sub == "set" && len(parts) >= 4:
		syncCmd = m.applyConfigSetting(parts[2], parts[3])
	case sub == "unset" && len(parts) >= 3:
		syncCmd = m.applyConfigSetting(parts[2], "")
	}
	var styled []string
	for _, line := range strings.Split(result, "\n") {
		styled = append(styled, FooterMeta.Render(line))
	}
	return m, tea.Batch(syncCmd, PrintToScrollback(strings.Join(styled, "\n")))
}

// handleHelpCommand prints the command list and keyboard shortcuts.
func (m Model) handleHelpCommand(topic string) (tea.Model, tea.Cmd) {
	text, ok := renderHelp(topic)
	if !ok {
		return m, PrintToScrollback(m.renderError("No help for " + strings.TrimSpace(topic) + ". Type /help to see every command."))
	}
	return m, PrintToScrollback(text)
}

// handlePermissionsCommand shows or changes the tool permission mode.
func (m Model) handlePermissionsCommand(parts []string) (tea.Model, tea.Cmd) {
	if len(parts) < 2 {
		mode := m.Prefs.PermissionsMode
		if mode == "" {
			mode = "ask"
		}
		var lines []string
		lines = append(lines, FooterHead.Render("Permission Modes"))
		lines = append(lines, FooterMeta.Render(fmt.Sprintf("  Current: %s", mode)))
		lines = append(lines, "")
		lines = append(lines, FooterMeta.Render("  ask           prompt before bash and file edits (default)"))
		lines = append(lines, FooterMeta.Render("  accept-edits  auto-approve file edits in project; ask for bash"))
		lines = append(lines, FooterMeta.Render("  full-auto     auto-approve except .env, credentials, ssh keys"))
		lines = append(lines, "")
		lines = append(lines, FooterMeta.Render("  Usage: /permissions <ask|accept-edits|full-auto>"))
		lines = append(lines, FooterMeta.Render("  Or: /config set permissions.mode <mode>"))
		lines = append(lines, "")
		lines = append(lines, FooterMeta.Render("  /permissions <mode> changes the saved default for every session."))
		lines = append(lines, FooterMeta.Render("  The approval dialog's \"don't ask again for edits in this session\""))
		lines = append(lines, FooterMeta.Render("  affects only the current session and leaves the saved default alone."))
		return m, PrintToScrollback(strings.Join(lines, "\n"))
	}
	rawMode := strings.ToLower(strings.TrimSpace(parts[1]))
	newMode := permissions.NormalizeMode(rawMode)
	if newMode == permissions.ModeAsk && rawMode != "ask" && rawMode != "default" {
		return m, PrintToScrollback(m.renderError("unknown permissions mode: " + parts[1] + " (use ask, accept-edits, or full-auto)"))
	}
	return m.applyPermissionMode(newMode)
}

// applyPermissionMode changes the permission mode: for a Hub session only
// that session, otherwise the saved default, which the worker applies.
func (m Model) applyPermissionMode(newMode string) (tea.Model, tea.Cmd) {
	if m.hubAccount {
		return m.setHubSessionPermissions(newMode)
	}
	prevMode := m.Prefs.PermissionsMode
	if err := m.Prefs.Set("permissions.mode", newMode); err != nil {
		return m, PrintToScrollback(m.renderError(err.Error()))
	}
	if err := config.SavePreferences(m.Prefs); err != nil {
		return m, PrintToScrollback(m.renderError("save config: " + err.Error()))
	}
	if m.Daemon == nil {
		return m, PrintToScrollback(WelcomeStyle.Render("Permission mode set to: " + newMode))
	}
	d := m.Daemon
	m.pendingWork = "Applying the permission mode on the worker…"
	return m, func() tea.Msg {
		_, err := d.SetConfig("permissions.mode", newMode)
		return permissionsAppliedMsg{mode: newMode, prevMode: prevMode, err: err}
	}
}

// permissionsAppliedMsg reports whether the worker accepted a /permissions change.
type permissionsAppliedMsg struct {
	mode     string
	prevMode string
	err      error
	// session is set for a Hub session: only that session changed, and
	// nothing was saved locally.
	session bool
	// quiet is set for a Shift+Tab change: the footer shows the new mode,
	// so only a failure is printed.
	quiet bool
}

// handlePermissionsApplied reports the worker's answer. On failure it restores
// the previous local mode so local and worker modes stay aligned, unless the
// mode was changed again while the request was in flight.
func (m Model) handlePermissionsApplied(msg permissionsAppliedMsg) (tea.Model, tea.Cmd) {
	m.pendingWork = ""
	if msg.err != nil && msg.mode == permissions.ModeFullAuto {
		m.fullAutoRefused = true
	}
	if msg.session {
		return m.handleHubSessionPermissions(msg)
	}
	if msg.err == nil {
		if msg.quiet {
			return m, nil
		}
		return m, PrintToScrollback(WelcomeStyle.Render("Permission mode set to: " + msg.mode))
	}
	text := "failed to apply permission mode on worker: " + msg.err.Error()
	if m.Prefs.PermissionsMode == msg.mode {
		// Assign directly: Set rejects "", the default unset mode.
		m.Prefs.PermissionsMode = msg.prevMode
		if saveErr := config.SavePreferences(m.Prefs); saveErr != nil {
			text += " (restoring local mode also failed: " + saveErr.Error() + ")"
		}
	}
	return m, PrintToScrollback(m.renderError(text))
}

// handleThinkingCommand controls thinking display and budget.
func (m Model) handleThinkingCommand(parts []string) (tea.Model, tea.Cmd) {
	if len(parts) < 2 {
		// No argument: toggle display.
		m.thinkingDisplay = !m.thinkingDisplay
		state := "off"
		if m.thinkingDisplay {
			state = "on"
		}
		return m, PrintToScrollback(WelcomeStyle.Render("Thinking display: " + state))
	}
	sub := strings.ToLower(parts[1])
	switch sub {
	case "on":
		m.thinkingDisplay = true
		return m, PrintToScrollback(WelcomeStyle.Render("Thinking display: on"))
	case "off":
		m.thinkingDisplay = false
		return m, PrintToScrollback(WelcomeStyle.Render("Thinking display: off"))
	case "toggle":
		m.thinkingDisplay = !m.thinkingDisplay
		state := "off"
		if m.thinkingDisplay {
			state = "on"
		}
		return m, PrintToScrollback(WelcomeStyle.Render("Thinking display: " + state))
	case "budget":
		if len(parts) < 3 {
			return m, PrintToScrollback(m.renderError("Usage: /thinking budget <N>"))
		}
		n, err := strconv.Atoi(parts[2])
		if err != nil || n < 0 {
			return m, PrintToScrollback(m.renderError("budget must be a non-negative integer"))
		}
		m.thinkingBudgetPending = n
		m.Prefs.ThinkingBudget = n
		if saveErr := config.SavePreferences(m.Prefs); saveErr != nil {
			return m, PrintToScrollback(m.renderError("save config: " + saveErr.Error()))
		}
		return m, PrintToScrollback(WelcomeStyle.Render(fmt.Sprintf("Thinking budget set to %d tokens", n)))
	default:
		return m, PrintToScrollback(m.renderError("Usage: /thinking [on|off|toggle|budget N]"))
	}
}

// handleModeCommand shows or switches the chat mode.
func (m Model) handleModeCommand(parts []string) (tea.Model, tea.Cmd) {
	if len(parts) < 2 {
		// Show current mode and available options
		icon, label, desc := ModeInfo(m.chatMode)
		var lines []string
		lines = append(lines, FooterHead.Render("Chat Modes"))
		lines = append(lines, FooterMeta.Render(fmt.Sprintf("  Current: %s %s (%s)", icon, label, desc)))
		lines = append(lines, "")
		lines = append(lines, FooterMeta.Render("  code       read, edit, run commands (default)"))
		lines = append(lines, FooterMeta.Render("  ask        read-only, answer questions"))
		lines = append(lines, FooterMeta.Render("  architect  plan changes without editing"))
		lines = append(lines, "")
		lines = append(lines, FooterMeta.Render("  Usage: /mode <code|ask|architect>"))
		return m, PrintToScrollback(strings.Join(lines, "\n"))
	}
	newMode := strings.ToLower(parts[1])
	switch newMode {
	case "code":
		m.chatMode = ModeCode
	case "ask":
		m.chatMode = ModeAsk
	case "architect":
		m.chatMode = ModeArchitect
	default:
		return m, PrintToScrollback(m.renderError("Unknown mode: " + newMode + " (use: code, ask, architect)"))
	}
	icon, label, desc := ModeInfo(m.chatMode)
	return m, PrintToScrollback(WelcomeStyle.Render(fmt.Sprintf("Switched to %s %s mode (%s)", icon, label, desc)))
}
