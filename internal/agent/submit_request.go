// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package agent

import (
	"context"
	"strings"

	"github.com/batalabs/muxd/internal/mcp"
	"github.com/batalabs/muxd/internal/projectrules"
	"github.com/batalabs/muxd/internal/provider"
	"github.com/batalabs/muxd/internal/tools"
)

// mcpInterface returns mgr as a tools.MCPManager, or a true nil when there
// is no manager. A nil *mcp.Manager stored in the interface would not equal
// nil, so ExecuteToolCall's "no MCP manager" check would miss it and panic.
func mcpInterface(mgr *mcp.Manager) tools.MCPManager {
	if mgr == nil {
		return nil
	}
	return mgr
}

// newToolContext builds the ToolContext for one loop iteration so hot-reloaded
// config is picked up. The caller must hold a.mu.
func (a *Service) newToolContext(ctx context.Context, cwd string, disabled map[string]bool, mcpMgr *mcp.Manager) *tools.ToolContext {
	toolCtx := &tools.ToolContext{
		Ctx:            ctx,
		Cwd:            cwd,
		Todos:          &a.todos,
		Memory:         a.memory,
		PlanMode:       &a.planMode,
		Disabled:       disabled,
		PushHubMemory:  a.pushHubMemory,
		SessionID:      a.sessionID(),
		HubDiscovery:   a.hubDiscovery,
		HubDispatch:    a.hubDispatch,
		BraveAPIKey:    a.braveAPIKey,
		TextbeltAPIKey: a.textbeltAPIKey,
		MCP:            mcpInterface(mcpMgr),
		CustomTools:    a.customTools,
		Background:     a.bgJobs,
		ConsultFunc: func(summary string) (string, string, error) {
			response, err := a.Consult(summary)
			if err != nil {
				return "", "", err
			}
			a.mu.Lock()
			modelConsult := a.modelConsult
			a.mu.Unlock()
			return modelConsult, response, nil
		},
	}
	if schedStore, ok := a.store.(ScheduledToolJobStore); ok {
		toolCtx.ScheduleTool = schedStore.CreateScheduledToolJob
		toolCtx.ListScheduledJobs = func(toolName string, limit int) ([]tools.ScheduledJobInfo, error) {
			jobs, err := schedStore.ListScheduledToolJobs(limit)
			if err != nil {
				return nil, err
			}
			var out []tools.ScheduledJobInfo
			for _, j := range jobs {
				// An empty toolName (schedule_list) means every job.
				if toolName != "" && j.ToolName != toolName {
					continue
				}
				out = append(out, tools.ScheduledJobInfo{
					ID:           j.ID,
					ToolName:     j.ToolName,
					ToolInput:    j.ToolInput,
					ScheduledFor: j.ScheduledFor,
					Recurrence:   j.Recurrence,
					Status:       j.Status,
					CreatedAt:    j.CreatedAt,
				})
			}
			return out, nil
		}
		toolCtx.CancelScheduledJob = schedStore.CancelScheduledToolJob
		toolCtx.UpdateScheduledJob = schedStore.UpdateScheduledToolJob
	}
	if !a.isSubAgent {
		toolCtx.SpawnAgent = a.SpawnSubAgent
		taskLimit, totalLimit := a.pipelineLimits()
		toolCtx.RunPipeline = func(pCtx context.Context, taskInputs []tools.PipelineTaskInput, onProgress func(map[string]*tools.PipelineResultInfo, map[string][]string)) (map[string]*tools.PipelineResultInfo, error) {
			agentTasks := make([]PipelineTask, len(taskInputs))
			for i, t := range taskInputs {
				agentTasks[i] = PipelineTask{ID: t.ID, Description: t.Description, Prompt: t.Prompt, DependsOn: t.DependsOn}
			}
			p, err := NewPipeline(agentTasks, func(results map[string]*PipelineResult, deps map[string][]string) {
				if onProgress != nil {
					onProgress(convertPipelineResults(results), deps)
				}
			})
			if err != nil {
				return nil, err
			}
			p.SetLimits(taskLimit, totalLimit)
			spawn := func(ctx context.Context, desc, prompt string, onActivity func(string)) (string, error) {
				return a.spawnSubAgentWithActivity(ctx, desc, prompt, onActivity)
			}
			results, runErr := p.Run(pCtx, spawn)
			return convertPipelineResults(results), runErr
		}
	}
	return toolCtx
}

// buildTurnRequest assembles the tool specs and system prompt for the next
// provider call.
func (a *Service) buildTurnRequest(cwd string, disabled map[string]bool, mcpMgr *mcp.Manager, toolCtx *tools.ToolContext) ([]provider.ToolSpec, string) {
	var toolSpecs []provider.ToolSpec
	if a.isSubAgent {
		toolSpecs = tools.AllToolSpecsForSubAgent()
	} else {
		toolSpecs = tools.AllToolSpecsForModeWithDisabled(a.planMode, disabled)
	}
	toolSpecs = withoutUnwiredHubTools(toolSpecs, toolCtx)

	// Apply worker tool allowlist if set
	a.mu.Lock()
	allowedTools := a.allowedTools
	a.mu.Unlock()
	if allowedTools != nil {
		var filtered []provider.ToolSpec
		for _, spec := range toolSpecs {
			if allowedTools[spec.Name] {
				filtered = append(filtered, spec)
			}
		}
		toolSpecs = filtered
	}
	// Append MCP tool specs (filtered by disabled set and allowlist).
	var mcpToolNames []string
	if mcpMgr != nil {
		for _, spec := range mcpMgr.ToolSpecs() {
			if !disabled[spec.Name] && (allowedTools == nil || allowedTools[spec.Name]) {
				toolSpecs = append(toolSpecs, spec)
				mcpToolNames = append(mcpToolNames, spec.Name)
			}
		}
	}
	// Append custom tool specs (filtered by disabled set and allowlist).
	if toolCtx.CustomTools != nil {
		for _, spec := range toolCtx.CustomTools.Specs() {
			if !disabled[spec.Name] && (allowedTools == nil || allowedTools[spec.Name]) {
				toolSpecs = append(toolSpecs, spec)
			}
		}
	}
	memoryText := ""
	if a.memory != nil {
		memoryText = a.memory.FormatForPrompt()
	}
	// Load and append context doc if available.
	a.mu.Lock()
	cdPath := a.contextDocPath
	a.mu.Unlock()
	if cdPath != "" {
		if doc, err := loadContextDoc(cdPath); err == nil {
			if contextText := doc.FormatForPrompt(); contextText != "" {
				memoryText += "\n\n" + contextText
			}
		}
		// Silently ignore errors — context doc is best-effort.
	}
	a.mu.Lock()
	currentChatMode := a.chatMode
	currentRepoMap := a.repoMap
	a.mu.Unlock()
	rulesText := projectrules.FormatForPrompt(projectrules.Load(cwd))
	if rulesText != "" {
		memoryText = strings.TrimSpace(memoryText + "\n\n" + rulesText)
	}
	a.debugf("BuildSystemPrompt: mode=%s", currentChatMode)
	toolNames := make([]string, 0, len(toolSpecs))
	for _, s := range toolSpecs {
		toolNames = append(toolNames, s.Name)
	}
	system := provider.BuildSystemPrompt(cwd, mcpToolNames, memoryText, currentChatMode, currentRepoMap, toolNames)
	return toolSpecs, system
}

// sessionID returns the ID of the session this agent runs, or "" before one
// exists. Tools that act for the session's owner on the Hub need it.
func (a *Service) sessionID() string {
	if a.session == nil {
		return ""
	}
	return a.session.ID
}

// withoutUnwiredHubTools drops hub_discovery and hub_dispatch unless their
// Hub callbacks are wired, so the model is never offered a tool that can only
// fail. The system prompt is built from the filtered list.
func withoutUnwiredHubTools(specs []provider.ToolSpec, toolCtx *tools.ToolContext) []provider.ToolSpec {
	wired := map[string]bool{
		"hub_discovery": toolCtx != nil && toolCtx.HubDiscovery != nil,
		"hub_dispatch":  toolCtx != nil && toolCtx.HubDispatch != nil,
	}
	filtered := make([]provider.ToolSpec, 0, len(specs))
	for _, spec := range specs {
		if tools.IsHubTool(spec.Name) && !wired[spec.Name] {
			continue
		}
		filtered = append(filtered, spec)
	}
	return filtered
}
