// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package agent

import (
	"context"
	"time"

	"github.com/batalabs/muxd/internal/config"
	"github.com/batalabs/muxd/internal/mcp"
	"github.com/batalabs/muxd/internal/tools"
)

// SetBraveAPIKey sets the Brave Search API key from preferences.
func (a *Service) SetBraveAPIKey(key string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.braveAPIKey = key
}

// SetTextbeltAPIKey sets the Textbelt SMS API key from preferences.
func (a *Service) SetTextbeltAPIKey(key string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.textbeltAPIKey = key
}

// SetUserRenamed marks the session as manually renamed by the user,
// preventing auto-title generation from overwriting it.
func (a *Service) SetUserRenamed() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.userRenamed = true
	a.titled = true
}

// SetModelCompact sets the model ID for compaction summaries.
func (a *Service) SetModelCompact(id string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.modelCompact = id
}

// SetModelTitle sets the model ID for auto-title generation.
func (a *Service) SetModelTitle(id string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.modelTitle = id
}

// SetModelTags sets the model ID for auto-tag generation.
func (a *Service) SetModelTags(id string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.modelTags = id
}

// SetModelConsult sets the model specifier for second-opinion consult calls.
func (a *Service) SetModelConsult(model string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.modelConsult = model
}

// ConsultModel returns the configured consult model specifier.
func (a *Service) ConsultModel() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.modelConsult
}

// SetPreferences stores the full preferences for API key resolution.
func (a *Service) SetPreferences(prefs config.Preferences) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.prefs = prefs
}

// SetMCPManager sets the MCP server manager for tool routing.
func (a *Service) SetMCPManager(m *mcp.Manager) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.mcpManager = m
}

// SetCustomTools sets the custom tool registry for this agent.
func (a *Service) SetCustomTools(r *tools.CustomToolRegistry) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.customTools = r
}

// SetContextDocPath sets the path of the per-session living context doc.
// The doc is loaded and injected into the system prompt on every turn.
func (a *Service) SetContextDocPath(path string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.contextDocPath = path
}

// SetMemory sets the per-project memory store.
func (a *Service) SetMemory(m *tools.ProjectMemory) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.memory = m
}

// SetPushHubMemory sets the callback for pushing shared facts to the hub.
func (a *Service) SetPushHubMemory(fn func(facts map[string]string) error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.pushHubMemory = fn
}

// SetHubDiscovery sets the callback that lists the workers this session's
// owner may use. A nil callback hides hub_discovery from the model.
func (a *Service) SetHubDiscovery(fn func(context.Context, string) ([]tools.HubNodeInfo, error)) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.hubDiscovery = fn
}

// SetHubDispatch sets the callback that runs a prompt on another worker. A nil
// callback hides hub_dispatch from the model.
func (a *Service) SetHubDispatch(fn func(context.Context, tools.HubDispatchRequest) (tools.HubDispatchResult, error)) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.hubDispatch = fn
}

// SetDisabledTools replaces the user-disabled tools set.
func (a *Service) SetDisabledTools(disabled map[string]bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.disabledTools = make(map[string]bool, len(disabled))
	for k, v := range disabled {
		if v {
			a.disabledTools[k] = true
		}
	}
}

// SetChatMode sets the agent's interaction mode: "code", "ask", or "architect".
// In "ask" mode, write tools are disabled for read-only operation.
// In "architect" mode, the agent plans changes without executing them.
func (a *Service) SetChatMode(mode string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.chatMode = mode
	// Enable plan mode for architect mode
	if mode == "architect" || mode == "ask" {
		a.planMode = true
	} else {
		a.planMode = false
	}
}

// SetRepoMap sets the cached codebase symbol map for context.
func (a *Service) SetRepoMap(repoMap string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.repoMap = repoMap
}

// SetAllowedTools sets the tool allowlist for the agent. When set, only
// these tools will be available. Pass nil to allow all tools.
func (a *Service) SetAllowedTools(tools []string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if tools == nil {
		a.allowedTools = nil
		return
	}
	a.allowedTools = make(map[string]bool, len(tools))
	for _, t := range tools {
		a.allowedTools[t] = true
	}
}

// SetMaxTokensPerTurn caps the total tokens per agent turn. 0 = unlimited.
func (a *Service) SetMaxTokensPerTurn(max int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.maxTokensPerTurn = max
}

// SetMaxCostPerTurn caps the estimated cost per agent turn. 0 = unlimited.
func (a *Service) SetMaxCostPerTurn(max float64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.maxCostPerTurn = max
}

// SetMaxIterations caps the agent loop iterations per turn. 0 = use default.
func (a *Service) SetMaxIterations(max int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.maxIterations = max
}

// SetPipelineLimits sets the parallel tool's per-task and overall time
// limits. 0 keeps the default (DefaultPipelineTaskTimeout,
// DefaultPipelineTimeout).
func (a *Service) SetPipelineLimits(task, total time.Duration) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.pipelineTaskTimeout = task
	a.pipelineTimeout = total
}

// pipelineLimits returns the parallel tool's time limits. The caller must
// hold a.mu.
func (a *Service) pipelineLimits() (task, total time.Duration) {
	task, total = DefaultPipelineTaskTimeout, DefaultPipelineTimeout
	if a.pipelineTaskTimeout > 0 {
		task = a.pipelineTaskTimeout
	}
	if a.pipelineTimeout > 0 {
		total = a.pipelineTimeout
	}
	return task, total
}

// SetGitAvailable configures git checkpoint support.
func (a *Service) SetGitAvailable(available bool, repoRoot string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.gitAvailable = available
	a.gitRepoRoot = repoRoot
}

// IsRunning reports whether a Submit is currently in progress.
func (a *Service) IsRunning() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.running
}

// BackgroundJobs returns shell jobs still running for this session.
func (a *Service) BackgroundJobs() []tools.BackgroundJobStatus {
	if a.bgJobs == nil {
		return nil
	}
	return a.bgJobs.ListRunning()
}
