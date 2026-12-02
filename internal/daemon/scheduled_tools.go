// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package daemon

import (
	"time"

	"github.com/batalabs/muxd/internal/agent"
	"github.com/batalabs/muxd/internal/config"
	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/store"
	"github.com/batalabs/muxd/internal/tools"
)

type daemonScheduledToolStore struct {
	st    *store.Store
	epoch string
}

func (d daemonScheduledToolStore) DueScheduledToolCalls(now time.Time, limit int) ([]tools.ScheduledToolCall, error) {
	items, err := d.st.DueScheduledToolJobs(now, limit)
	if err != nil {
		return nil, err
	}
	out := make([]tools.ScheduledToolCall, 0, len(items))
	for _, it := range items {
		out = append(out, tools.ScheduledToolCall{
			ID:           it.ID,
			Source:       "tool_job",
			ToolName:     it.ToolName,
			ToolInput:    it.ToolInput,
			ScheduledFor: it.ScheduledFor,
			Recurrence:   it.Recurrence,
		})
	}
	return out, nil
}

func (d daemonScheduledToolStore) ClaimScheduledToolCall(call tools.ScheduledToolCall, attempted time.Time) (tools.ScheduledToolCall, bool, error) {
	item, claimed, err := d.st.ClaimScheduledToolJob(call.ID, call.ScheduledFor, attempted, d.epoch)
	if !claimed || err != nil {
		return tools.ScheduledToolCall{}, false, err
	}
	call.ToolName, call.ToolInput, call.Recurrence = item.ToolName, item.ToolInput, item.Recurrence
	return call, true, nil
}

func (d daemonScheduledToolStore) MarkScheduledToolCallSucceeded(call tools.ScheduledToolCall, result string, completedAt time.Time) error {
	return d.st.MarkScheduledToolJobSucceeded(call.ID, result, completedAt)
}

func (d daemonScheduledToolStore) MarkScheduledToolCallFailed(call tools.ScheduledToolCall, errText, result string, attemptedAt time.Time) error {
	return d.st.MarkScheduledToolJobFailed(call.ID, errText, result, attemptedAt)
}

func (d daemonScheduledToolStore) RescheduleScheduledToolCall(call tools.ScheduledToolCall, next time.Time) error {
	return d.st.RescheduleScheduledToolJob(call.ID, next)
}

// newToolScheduler builds the scheduler that runs due scheduled tool calls
// and agent tasks. Tool contexts are built per call from current preferences.
func (s *Server) newToolScheduler() *tools.ToolCallScheduler {
	sched := tools.NewToolCallScheduler(
		daemonScheduledToolStore{st: s.store, epoch: s.executionEpoch},
		schedulerPollInterval,
		s.scheduledToolContext,
		func(call tools.ScheduledToolCall, ctx *tools.ToolContext) (string, bool, error) {
			s.logf("scheduler executing tool=%s id=%s", call.ToolName, call.ID)
			// Agent tasks spawn a full agent loop instead of a single tool call.
			if call.ToolName == tools.AgentTaskToolName {
				return s.executeScheduledAgentTask(call)
			}
			block := domain.ContentBlock{
				Type:      "tool_use",
				ToolUseID: call.ID,
				ToolName:  call.ToolName,
				ToolInput: call.ToolInput,
			}
			result, isErr := agent.ExecuteToolCall(block, ctx)
			if isErr {
				s.errorf("scheduler tool=%s failed: %s", call.ToolName, result)
			}
			return result, isErr, nil
		},
	)
	if s.logger != nil {
		sched.SetLogFunc(s.logger.Printf)
	}
	return sched
}

// scheduledJobInfos lists scheduled jobs for toolName; an empty toolName
// (schedule_list) lists every job.
func (s *Server) scheduledJobInfos(toolName string, limit int) ([]tools.ScheduledJobInfo, error) {
	jobs, err := s.store.ListScheduledToolJobs(limit)
	if err != nil {
		return nil, err
	}
	var out []tools.ScheduledJobInfo
	for _, j := range jobs {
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

// scheduledToolContext builds the tool context for one scheduled call from
// current preferences.
func (s *Server) scheduledToolContext() *tools.ToolContext {
	cwd, _ := s.fsRoot() // the paired workspace on an enrolled worker
	s.mu.Lock()
	defer s.mu.Unlock()
	disabled := map[string]bool{}
	allowed := map[string]bool{}
	braveKey := ""
	textbeltKey := ""
	if s.prefs != nil {
		disabled = s.prefs.DisabledToolsSet()
		allowed = s.prefs.ScheduledAllowedToolsSet()
		braveKey = config.SecretValue(*s.prefs, "brave.api_key")
		textbeltKey = config.SecretValue(*s.prefs, "textbelt.api_key")
	}
	planMode := false
	ctx := &tools.ToolContext{
		Cwd:                cwd,
		PlanMode:           &planMode,
		Disabled:           disabled,
		ScheduledAllowed:   allowed,
		BraveAPIKey:        braveKey,
		TextbeltAPIKey:     textbeltKey,
		ScheduleTool:       s.store.CreateScheduledToolJob,
		ListScheduledJobs:  s.scheduledJobInfos,
		CancelScheduledJob: s.store.CancelScheduledToolJob,
		UpdateScheduledJob: s.store.UpdateScheduledToolJob,
	}
	return ctx
}
