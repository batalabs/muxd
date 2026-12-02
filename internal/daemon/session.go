// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package daemon

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/batalabs/muxd/internal/agent"
	"github.com/batalabs/muxd/internal/config"
	"github.com/batalabs/muxd/internal/provider"
	"github.com/batalabs/muxd/internal/tools"
)

// ---------------------------------------------------------------------------
// Agent lifecycle
// ---------------------------------------------------------------------------

func (s *Server) getOrCreateAgent(sessionID string) (*agent.Service, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if ag, ok := s.agents[sessionID]; ok {
		// Sync provider if the agent was created before a model was configured.
		if !ag.HasProvider() && s.provider != nil {
			ag.SetProvider(s.provider, s.apiKey)
			ag.SetModel(s.modelLabel, s.modelID)
		}
		return ag, nil
	}

	sess, err := s.store.GetSession(sessionID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("%w: %s", errSessionNotFound, sessionID)
	}
	if err != nil {
		return nil, fmt.Errorf("loading session: %w", err)
	}
	if s.pairedWorkspace != "" && sess.ProjectPath != s.pairedWorkspace {
		return nil, errors.New("session workspace does not match this worker")
	}

	if s.newAgent == nil {
		return nil, fmt.Errorf("no agent factory configured")
	}

	prov, key, modelID, modelLabel := s.provider, s.apiKey, s.modelID, s.modelLabel
	if _, hosted := provider.HostedModelID(sess.Model); hosted {
		if s.hostedProvider == nil {
			return nil, errors.New("this worker is not paired for hosted inference")
		}
		prov, key, modelID, modelLabel = s.hostedProvider, "", sess.Model, sess.Model
	}
	ag := s.newAgent(key, modelID, modelLabel, s.store, sess, prov)

	// Try to resume messages from DB
	if msgs, err := s.store.GetMessages(sessionID); err == nil && len(msgs) > 0 {
		if err := ag.Resume(); err != nil {
			s.errorf("worker: resume agent %s: %v", sessionID, err)
		}
	}

	s.configureAgent(ag)

	s.agents[sessionID] = ag
	return ag, nil
}

// configureAgent sets up credentials, disabled tools, MCP, git, and memory
// on an agent. Must be called with s.mu held.
func (s *Server) configureAgent(ag *agent.Service) {
	if s.logger != nil {
		ag.SetLogger(s.logger)
	}
	if s.prefs != nil {
		if key := config.SecretValue(*s.prefs, "brave.api_key"); key != "" {
			ag.SetBraveAPIKey(key)
		}
		if key := config.SecretValue(*s.prefs, "textbelt.api_key"); key != "" {
			ag.SetTextbeltAPIKey(key)
		}
	}
	if s.prefs != nil {
		ag.SetDisabledTools(s.prefs.DisabledToolsSet())
	}
	_, hosted := provider.HostedModelID(ag.Session().Model)
	if s.prefs != nil && !hosted && s.provider != nil && s.prefs.ModelCompact != "" {
		_, compactID := provider.ResolveProviderAndModel(s.prefs.ModelCompact, s.provider.Name())
		ag.SetModelCompact(compactID)
	}
	if s.prefs != nil && !hosted && s.provider != nil && s.prefs.ModelTitle != "" {
		_, titleID := provider.ResolveProviderAndModel(s.prefs.ModelTitle, s.provider.Name())
		ag.SetModelTitle(titleID)
	}
	if s.prefs != nil && !hosted && s.provider != nil && s.prefs.ModelTags != "" {
		_, tagsID := provider.ResolveProviderAndModel(s.prefs.ModelTags, s.provider.Name())
		ag.SetModelTags(tagsID)
	}
	if s.prefs != nil {
		ag.SetPreferences(*s.prefs)
		if !hosted && s.prefs.ModelConsult != "" {
			ag.SetModelConsult(s.prefs.ModelConsult)
		}
		if s.prefs.ThinkingBudget > 0 {
			ag.SetThinkingBudget(s.prefs.ThinkingBudget)
		}
	}
	if s.mcpManager != nil {
		ag.SetMCPManager(s.mcpManager)
	}

	if s.customToolRegistry != nil {
		ag.SetCustomTools(s.customToolRegistry)
	}

	// Detect git repo
	if s.detectGitRepo != nil {
		// The paired workspace on an enrolled worker, like the file endpoints.
		projectRoot, _ := s.fsRoot()
		if root, ok := s.detectGitRepo(projectRoot); ok {
			ag.SetGitAvailable(true, root)
		}
	}

	// Set up project memory
	cwd := ag.Cwd
	if cwd == "" {
		cwd, _ = tools.Getwd()
	}
	if cwd != "" {
		ag.SetMemory(tools.NewProjectMemory(cwd))
	}

	// Build repo map for codebase context
	if cwd != "" && s.repoMapBuilder != nil {
		if repoMapStr, err := s.repoMapBuilder(cwd); err == nil && repoMapStr != "" {
			ag.SetRepoMap(repoMapStr)
		}
	}

	// Wire hub memory push if configured
	if s.pushHubMemory != nil {
		ag.SetPushHubMemory(s.pushHubMemory)
	}

	// Wire hub discovery if configured
	if s.hubDiscovery != nil {
		ag.SetHubDiscovery(s.hubDiscovery)
	}

	// Wire hub dispatch if configured
	if s.hubDispatch != nil {
		ag.SetHubDispatch(s.hubDispatch)
	}

	// Wire living context doc for context continuity across compactions
	if sess := ag.Session(); sess != nil {
		if dataDir, err := config.DataDir(); err == nil {
			docPath := agent.ContextDocPath(dataDir, sess.ID)
			ag.SetContextDocPath(docPath)
		}
	}
}

// ---------------------------------------------------------------------------
// Scheduled agent task execution
// ---------------------------------------------------------------------------

// executeScheduledAgentTask spawns a full agent loop for a scheduled agent task.
func (s *Server) executeScheduledAgentTask(call tools.ScheduledToolCall) (string, bool, error) {
	promptRaw, ok := call.ToolInput["prompt"]
	if !ok {
		return "", true, fmt.Errorf("agent task missing prompt")
	}
	prompt, _ := promptRaw.(string)
	if strings.TrimSpace(prompt) == "" {
		return "", true, fmt.Errorf("agent task has empty prompt")
	}

	// Create ephemeral session for this scheduled task.
	sess, err := s.store.CreateSession("__scheduled_task__", s.modelID)
	if err != nil {
		return "", true, fmt.Errorf("creating scheduled task session: %w", err)
	}

	if s.newAgent == nil {
		return "", true, fmt.Errorf("no agent factory configured")
	}

	s.mu.Lock()
	ag := s.newAgent(s.apiKey, s.modelID, s.modelLabel, s.store, sess, s.provider)
	s.configureAgent(ag)
	// Keep the user's disabled tools and also disable ask_user: in headless
	// mode there is no one to answer.
	disabled := map[string]bool{}
	if s.prefs != nil {
		disabled = s.prefs.DisabledToolsSet()
	}
	disabled["ask_user"] = true
	s.mu.Unlock()
	ag.SetDisabledTools(disabled)

	var result strings.Builder
	var runErr error
	const maxResultSize = 50 * 1024

	ag.Submit(prompt, func(evt agent.Event) {
		switch evt.Kind {
		case agent.EventDelta:
			if result.Len() < maxResultSize {
				result.WriteString(evt.DeltaText)
			}
		case agent.EventError:
			if evt.Err != nil {
				runErr = evt.Err
				result.WriteString("\nError: " + evt.Err.Error())
			}
		}
	})

	out := result.String()
	if len(out) > maxResultSize {
		out = out[:maxResultSize] + "\n... (truncated at 50KB)"
	}

	return out, runErr != nil, runErr
}
