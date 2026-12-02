// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

// Package permissions implements tool approval policies for destructive agent actions.
package permissions

import (
	"fmt"
	"path/filepath"
	"strings"
)

const (
	ModeAsk         = "ask"
	ModeAcceptEdits = "accept-edits"
	ModeFullAuto    = "full-auto"
)

// NormalizeMode returns a canonical permission mode string.
func NormalizeMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "", ModeAsk, "default":
		return ModeAsk
	case ModeAcceptEdits, "accept_edits", "acceptedits":
		return ModeAcceptEdits
	case ModeFullAuto, "full_auto", "fullauto", "yolo", "auto":
		return ModeFullAuto
	default:
		return ModeAsk
	}
}

// IsWriteTool reports whether the tool modifies the filesystem or runs shell
// commands. These are the "edit-class" tools that accept-edits mode
// auto-approves (subject to path containment).
func IsWriteTool(name string) bool {
	switch name {
	case "file_write", "file_edit", "bash", "patch_apply", "bash_background":
		return true
	default:
		// bash_output, bash_kill, bash_list are read/control only
		return false
	}
}

// IsSideEffectTool reports whether the tool has an external side effect
// (network request, messaging, scheduling a future run, dispatching to another
// node, or creating an executable custom tool). These require approval in every
// mode except full-auto — accept-edits only auto-approves edit-class tools, not
// external actions.
func IsSideEffectTool(name string) bool {
	switch name {
	case "http_request", "sms_send", "sms_schedule",
		"schedule_task", "hub_dispatch", "tool_create", "tool_register":
		return true
	default:
		return false
	}
}

// RequiresGate reports whether a tool call must pass through the permission gate
// (deny check + approval) rather than executing freely.
func RequiresGate(name string) bool {
	return IsWriteTool(name) || IsSideEffectTool(name)
}

// NeedsApproval reports whether the tool call requires user confirmation for mode.
func NeedsApproval(mode, toolName, cwd string, input map[string]any) bool {
	if !RequiresGate(toolName) {
		return false
	}
	mode = NormalizeMode(mode)
	switch mode {
	case ModeFullAuto:
		if IsDenied(toolName, cwd, input) {
			return true
		}
		return false
	case ModeAcceptEdits:
		// Side-effect tools are never auto-approved by accept-edits; only
		// edit-class tools targeting a verifiable in-cwd path are.
		if IsSideEffectTool(toolName) {
			return true
		}
		if toolName == "bash" || toolName == "bash_background" {
			return true
		}
		// patch_apply carries no inspectable path input, so its target cannot
		// be verified as in-cwd here — require approval.
		if toolName == "patch_apply" {
			return true
		}
		if path, ok := toolPath(toolName, input); ok {
			if IsDeniedPath(path, cwd) || !pathUnderCwd(path, cwd) {
				return true
			}
		}
		return false
	default: // ask
		return true
	}
}

// IsDenied reports whether the operation must be blocked (even in full-auto).
func IsDenied(toolName, cwd string, input map[string]any) bool {
	if path, ok := toolPath(toolName, input); ok {
		return IsDeniedPath(path, cwd)
	}
	if toolName == "bash" || toolName == "bash_background" {
		if cmd, ok := input["command"].(string); ok {
			return commandTouchesDenied(cmd)
		}
	}
	return false
}

func toolPath(toolName string, input map[string]any) (string, bool) {
	switch toolName {
	case "file_write", "file_edit", "patch_apply":
		if p, ok := input["path"].(string); ok && p != "" {
			return p, true
		}
	}
	return "", false
}

// IsDeniedPath returns true for sensitive paths (.env, credentials, ssh keys, etc.).
func IsDeniedPath(path, cwd string) bool {
	if path == "" {
		return false
	}
	if IsCredentialPath(path, cwd) {
		return true
	}
	abs := absolutePath(path, cwd)
	lower := strings.ToLower(filepath.ToSlash(abs))
	base := strings.ToLower(filepath.Base(abs))

	// Write-only denials: reading these is fine, editing them is not.
	deniedParts := []string{"/node_modules/", "/.git/objects/"}
	for _, part := range deniedParts {
		if strings.Contains(lower, part) {
			return true
		}
	}
	if strings.Contains(lower, "/.muxd/") && strings.Contains(base, "config") {
		return true
	}
	return false
}

func pathUnderCwd(path, cwd string) bool {
	if cwd == "" {
		return true
	}
	absPath := path
	if !filepath.IsAbs(absPath) {
		absPath = filepath.Join(cwd, path)
	}
	absPath, err1 := filepath.Abs(absPath)
	absCwd, err2 := filepath.Abs(cwd)
	if err1 != nil || err2 != nil {
		return strings.HasPrefix(filepath.Clean(path), filepath.Clean(cwd))
	}
	rel, err := filepath.Rel(absCwd, absPath)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func commandTouchesDenied(command string) bool {
	// Windows paths use backslashes; the fragments use forward slashes.
	lower := strings.ToLower(strings.ReplaceAll(command, `\`, "/"))
	for _, frag := range credentialCommandFragments {
		if strings.Contains(lower, frag) {
			return true
		}
	}
	return false
}

// FormatPrompt builds the user-facing approval prompt for a tool call.
func FormatPrompt(toolName string, input map[string]any) string {
	var b strings.Builder
	fmt.Fprintf(&b, "[Permission required] Allow %s?\n", toolName)
	switch toolName {
	case "bash", "bash_background":
		if cmd, ok := input["command"].(string); ok {
			fmt.Fprintf(&b, "  command: %s\n", truncate(cmd, 500))
		}
	case "file_write", "file_edit", "patch_apply":
		if p, ok := input["path"].(string); ok {
			fmt.Fprintf(&b, "  path: %s\n", p)
		}
		if toolName == "file_edit" {
			if old, ok := input["old_string"].(string); ok {
				fmt.Fprintf(&b, "  old_string: %s\n", truncate(old, 200))
			}
		}
	case "hub_dispatch":
		// The remote agent can edit files and run commands on that worker.
		if worker, ok := input["worker"].(string); ok {
			fmt.Fprintf(&b, "  worker: %s\n", worker)
		}
		if model, ok := input["model"].(string); ok && model != "" {
			fmt.Fprintf(&b, "  model: %s\n", model)
		}
		if prompt, ok := input["prompt"].(string); ok {
			fmt.Fprintf(&b, "  prompt: %s\n", truncate(prompt, 1000))
		}
		b.WriteString("  The other worker's agent can edit files and run commands in its workspace.\n")
	default:
		for _, k := range []string{"path", "command"} {
			if v, ok := input[k].(string); ok && v != "" {
				fmt.Fprintf(&b, "  %s: %s\n", k, truncate(v, 300))
			}
		}
	}
	b.WriteString("\nReply allow/deny. Shortcuts: a = allow, d = deny.")
	return b.String()
}

// ParseApproval interprets the user's answer. Empty string counts as deny.
func ParseApproval(answer string) bool {
	a := strings.ToLower(strings.TrimSpace(answer))
	switch a {
	case "y", "yes", "allow", "a", "approve", "ok", "1", "true":
		return true
	case "d", "deny", "n", "no", "0", "false":
		return false
	default:
		return false
	}
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "..."
}
