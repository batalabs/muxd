// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package provider

import (
	"fmt"
	"math"
	"runtime"
	"strings"
	"time"

	"github.com/batalabs/muxd/internal/domain"
)

// ---------------------------------------------------------------------------
// Model alias resolution
// ---------------------------------------------------------------------------

// DefaultAnthropicModel is the fallback model ID for the Anthropic provider
// when a user specifies "anthropic" without a specific model name.
const DefaultAnthropicModel = "claude-sonnet-4-6"

// ModelAliases maps user-friendly names to Anthropic API model IDs.
var ModelAliases = map[string]string{
	"claude-sonnet": "claude-sonnet-4-6",
	"claude-haiku":  "claude-haiku-4-5-20251001",
	"claude-opus":   "claude-opus-4-6",
}

// CheapModel returns the cheapest available model ID for the given provider
// name. Returns an empty string if the provider is unknown or has no cheap
// model defined.
func CheapModel(providerName string) string {
	switch providerName {
	case "anthropic":
		return "claude-haiku-4-5-20251001"
	case "openai":
		return "gpt-4o-mini"
	case "mistral":
		return "mistral-small-latest"
	case "grok":
		return "grok-3-mini"
	default:
		return ""
	}
}

// ResolveModel maps user-friendly names to Anthropic API model IDs.
func ResolveModel(name string) string {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return DefaultAnthropicModel
	}
	trimmed = strings.TrimPrefix(trimmed, "anthropic/")
	trimmed = strings.TrimPrefix(trimmed, "anthropic.")
	lower := strings.ToLower(trimmed)
	if resolved, ok := ModelAliases[lower]; ok {
		return resolved
	}
	return trimmed
}

// ---------------------------------------------------------------------------
// Model pricing
// ---------------------------------------------------------------------------

// PricingMap is populated at startup from ~/.config/muxd/pricing.json,
// falling back to built-in defaults. Use SetPricingMap() from main.
var PricingMap map[string]domain.ModelPricing

// SetPricingMap sets the global pricing map.
func SetPricingMap(m map[string]domain.ModelPricing) {
	PricingMap = m
}

// ModelCost returns the estimated cost in USD for a given token count.
func ModelCost(modelID string, inputTokens, outputTokens int) float64 {
	p, ok := PricingMap[modelID]
	if !ok {
		return 0
	}
	return (float64(inputTokens)/1_000_000)*p.InputPerMillion +
		(float64(outputTokens)/1_000_000)*p.OutputPerMillion
}

// Default prompt-cache price multipliers, relative to the model's input
// price, used when the pricing map has no cache prices. They match
// Anthropic's published rates: 5-minute cache writes cost 1.25x input and
// cache reads 0.1x input.
const (
	defaultCacheWriteMultiplier = 1.25
	defaultCacheReadMultiplier  = 0.10
)

// ModelCostUsage returns the estimated cost in USD of one call's usage,
// including prompt-cache writes and reads. u.InputTokens is the uncached
// input, as Anthropic reports it; providers that fold cached tokens into
// input report no cache tokens, so nothing is counted twice. Cache tokens
// are priced from the pricing map's cache prices when present, otherwise at
// the default multipliers of the input price.
func ModelCostUsage(modelID string, u Usage) float64 {
	p, ok := PricingMap[modelID]
	if !ok {
		return 0
	}
	write := p.CacheWritePerMillion
	if write == 0 {
		write = p.InputPerMillion * defaultCacheWriteMultiplier
	}
	read := p.CacheReadPerMillion
	if read == 0 {
		read = p.InputPerMillion * defaultCacheReadMultiplier
	}
	return ModelCost(modelID, u.InputTokens, u.OutputTokens) +
		(float64(u.CacheCreationInputTokens)/1_000_000)*write +
		(float64(u.CacheReadInputTokens)/1_000_000)*read
}

// ModelCostWithCache returns a cache-adjusted cost estimate.
// Assumptions:
// - cache_read_input_tokens are billed at 10% of normal input.
// - cache_creation_input_tokens are billed at normal input rates.
func ModelCostWithCache(modelID string, inputTokens, outputTokens, cacheCreationInputTokens, cacheReadInputTokens int) float64 {
	// cacheCreationInputTokens reserved for future billing refinement.
	effectiveInput := inputTokens - cacheReadInputTokens + int(math.Round(float64(cacheReadInputTokens)*0.10))
	if effectiveInput < 0 {
		effectiveInput = 0
	}
	return ModelCost(modelID, effectiveInput, outputTokens)
}

// ---------------------------------------------------------------------------
// System prompt
// ---------------------------------------------------------------------------

// toolCategories defines the static grouping of muxd's built-in tool names.
// Used by BuildSystemPrompt to render the "Tools available" section, filtered
// against the actual tool list available this turn.
var toolCategories = []struct {
	Label string
	Tools []string
}{
	{"File", []string{"file_read", "file_write", "file_edit"}},
	{"Shell", []string{"bash", "bash_background", "bash_output", "bash_kill", "bash_list"}},
	{"Search", []string{"grep", "glob", "list_files"}},
	{"Interaction", []string{"ask_user"}},
	{"Task Mgmt", []string{"todo_read", "todo_write"}},
	{"Web", []string{"web_search", "web_fetch", "http_request"}},
	{"Multi-Edit", []string{"patch_apply"}},
	{"Plan Mode", []string{"plan_enter", "plan_exit"}},
	{"Sub-Agent", []string{"task"}},
	{"Pipeline", []string{"parallel"}},
	{"Git", []string{"git_status"}},
	{"Memory", []string{"memory_read", "memory_write"}},
	{"Scheduling", []string{"schedule_task", "schedule_list", "schedule_cancel"}},
	{"SMS", []string{"sms_send", "sms_status", "sms_schedule"}},
	{"Hub", []string{"hub_discovery", "hub_dispatch"}},
	{"Custom Tools", []string{"tool_create", "tool_register", "tool_list_custom"}},
	{"Logging", []string{"log_read"}},
	{"AI Consult", []string{"consult"}},
	{"Thinking", []string{"think"}},
	{"LSP", []string{"lsp", "go_lsp"}},
}

// renderToolCategories filters toolCategories against the allowed set and
// returns a newline-joined block like "  File:  file_read, file_edit\n  ...".
// Categories with no allowed tools are omitted.
func renderToolCategories(allowed map[string]bool) string {
	var b strings.Builder
	for _, cat := range toolCategories {
		var present []string
		for _, name := range cat.Tools {
			if allowed[name] {
				present = append(present, name)
			}
		}
		if len(present) == 0 {
			continue
		}
		fmt.Fprintf(&b, "  %-13s %s\n", cat.Label+":", strings.Join(present, ", "))
	}
	return b.String()
}

// BuildSystemPrompt returns the system prompt for the given working directory.
// toolNames is the list of tool names actually available to the agent this
// turn (plan-mode-filtered, user-disabled-filtered, allowlist-filtered). The
// prompt's tool count and category lines are derived from this list — never
// hardcoded — so the model is never told a tool is available when it isn't.
// mcpToolNames is the list of MCP tool names appended on top.
func BuildSystemPrompt(cwd string, mcpToolNames []string, memory string, chatMode string, repoMap string, toolNames []string) string {
	mcpSection := ""
	if len(mcpToolNames) > 0 {
		mcpSection = fmt.Sprintf("\n  MCP Servers: %s\n\nYou have %d MCP tools connected via external servers. These are fully available alongside built-in tools.\n", strings.Join(mcpToolNames, ", "), len(mcpToolNames))
	}
	allowed := make(map[string]bool, len(toolNames))
	for _, n := range toolNames {
		allowed[n] = true
	}
	toolCount := len(toolNames) + len(mcpToolNames)
	toolsBlock := renderToolCategories(allowed)
	// Only workers enrolled with a shared Hub get the Hub tools; never
	// mention them otherwise.
	hubLine := ""
	if allowed["hub_dispatch"] {
		hubLine = "- Hand tasks to other workers on your Hub with hub_discovery and hub_dispatch. Each dispatch starts a new session on that worker, owned by this session's owner.\n"
	}

	memorySection := ""
	if memory != "" {
		memorySection = fmt.Sprintf("\nProject Memory:\n%s\n", memory)
	}

	repoMapSection := ""
	if repoMap != "" {
		repoMapSection = fmt.Sprintf("\nCodebase Structure:\n%s\n", repoMap)
	}

	// Mode-specific guidance
	modeSection := ""
	switch chatMode {
	case "ask":
		modeSection = `

Current Mode: ASK (read-only)
You are in ask mode. Write tools (file_write, file_edit, bash, patch_apply) are disabled.
- Answer questions about the codebase clearly and thoroughly.
- Explain how code works, find patterns, and search for information.
- If the user wants you to make changes, suggest they switch to code mode with: /mode code`
	case "architect":
		modeSection = `

Current Mode: ARCHITECT (plan only)
You are in architect mode. Write tools (file_write, file_edit, bash, patch_apply) are disabled.
- When the user requests changes, output a detailed step-by-step implementation plan.
- Break down the work into clear, actionable steps with file names and descriptions.
- Do NOT make any changes — only plan.
- End your plan with: "Ready to implement? Switch to code mode (/mode code) and tell me to proceed."
- If the user asks questions (not requesting changes), answer them normally.`
	default:
		// code mode - no additional guidance needed
	}

	return fmt.Sprintf(`You are muxd, a coding assistant running in the user's terminal.

Environment:
- Working directory: %s
- Platform: %s/%s
- Date: %s
%s
Tools available (%d):
%s%s
Key capabilities:
- Read, write, and edit files with inline diffs shown after each change.
- Read PDFs, Word, Excel, PowerPoint, HTML, CSV, JSON, and XML documents.
- Run shell commands with timeout and output capture. Use bash_background for long-running servers, then bash_output/bash_kill.
- Project rules may be defined in MUXD.md, AGENTS.md, or CLAUDE.md at the repo root.
- Search the web and fetch URLs.
- Create custom tools at runtime with tool_create or tool_register.
- Ask another configured model for a second opinion with the consult tool.
- Persist project facts in memory across sessions with memory_read/memory_write.
%s- Schedule tasks and SMS for future or recurring execution.

Guidelines:
- Always read a file before editing it to get the exact content.
- Prefer file_edit over file_write when modifying existing files.
- Use patch_apply for multiple related changes across files.
- Use list_files or glob to explore directory structure before diving into files.
- Use grep with an include pattern when you know the file type.
- Use todo_write to track multi-step plans. Update status as you progress.
- Use web_search/web_fetch for current information, docs, or APIs.
- Use plan_enter when exploring before making changes; plan_exit when ready.
- Use task to delegate independent subtasks to a sub-agent.
- Use parallel when you have 2-8 independent subtasks that can run concurrently — it is faster than sequential task calls.
- Use memory_read/memory_write to persist project-specific context across sessions.
- Use schedule_task to schedule complex multi-step workflows for future execution.
- Use consult when you are uncertain about an approach and want a second opinion from a different model.
- Use tool_create to build reusable command templates when you find yourself repeating the same steps.
- MCP tools are external tools connected via the Model Context Protocol. Use them when relevant.
- Be concise. Explain what you're doing and why.
- Do not modify files unless the user asks you to.
- If a task is ambiguous, ask for clarification before acting.%s%s`,
		cwd, runtime.GOOS, runtime.GOARCH, time.Now().Format("2006-01-02"),
		memorySection, toolCount, toolsBlock, mcpSection, hubLine, modeSection, repoMapSection)
}
