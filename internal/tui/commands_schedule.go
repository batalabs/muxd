// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/batalabs/muxd/internal/tools"
)

func (m Model) handleRememberCommand(args []string) (tea.Model, tea.Cmd) {
	cwd, _ := tools.Getwd()
	if cwd == "" {
		return m, PrintToScrollback(m.renderError("Cannot determine working directory."))
	}

	mem := tools.NewProjectMemory(cwd)

	// /remember --remove <key>
	if len(args) >= 2 && args[0] == "--remove" {
		key := args[1]
		facts, err := mem.Load()
		if err != nil {
			return m, PrintToScrollback(m.renderError("Loading memory: " + err.Error()))
		}
		if _, ok := facts[key]; !ok {
			return m, PrintToScrollback(m.renderError("Key " + key + " not found in project memory."))
		}
		delete(facts, key)
		if err := mem.Save(facts); err != nil {
			return m, PrintToScrollback(m.renderError("Saving memory: " + err.Error()))
		}
		return m, PrintToScrollback(WelcomeStyle.Render("Removed memory fact: " + key))
	}

	// /remember <key> <value...>
	if len(args) < 2 {
		// Show current facts
		facts, err := mem.Load()
		if err != nil {
			return m, PrintToScrollback(m.renderError("Loading memory: " + err.Error()))
		}
		if len(facts) == 0 {
			return m, PrintToScrollback(FooterMeta.Render("No project memory facts stored. Usage: /remember <key> <value>"))
		}
		formatted := mem.FormatForPrompt()
		var lines []string
		lines = append(lines, FooterHead.Render("Project Memory"))
		for _, line := range strings.Split(formatted, "\n") {
			lines = append(lines, FooterMeta.Render("  "+line))
		}
		return m, PrintToScrollback(strings.Join(lines, "\n"))
	}

	key := args[0]
	value := strings.Join(args[1:], " ")

	facts, err := mem.Load()
	if err != nil {
		return m, PrintToScrollback(m.renderError("Loading memory: " + err.Error()))
	}
	facts[key] = value
	if err := mem.Save(facts); err != nil {
		return m, PrintToScrollback(m.renderError("Saving memory: " + err.Error()))
	}

	return m, PrintToScrollback(WelcomeStyle.Render(fmt.Sprintf("Saved memory fact: %s = %s", key, value)))
}

func (m Model) handleScheduleCommand(args []string) (tea.Model, tea.Cmd) {
	if m.Store == nil {
		return m, PrintToScrollback(m.renderError("Scheduler unavailable: no store configured."))
	}
	if len(args) == 0 {
		return m, PrintToScrollback(m.renderError("Usage: /schedule add <tool> <HH:MM|RFC3339> <json> [--daily|--hourly] | /schedule add-task <HH:MM|RFC3339> <prompt> [--daily|--hourly] | /schedule list | /schedule cancel <id>"))
	}
	switch strings.ToLower(args[0]) {
	case "list":
		items, err := m.Store.ListScheduledToolJobs(100)
		if err != nil {
			return m, PrintToScrollback(m.renderError("Failed to list scheduled jobs: " + err.Error()))
		}
		if len(items) == 0 {
			return m, PrintToScrollback(WelcomeStyle.Render("No scheduled jobs."))
		}
		var lines []string
		lines = append(lines, FooterHead.Render("Scheduled jobs"))
		for _, it := range items {
			id := it.ID
			if len(id) > 8 {
				id = id[:8]
			}
			displayName := it.ToolName
			if it.ToolName == tools.AgentTaskToolName {
				displayName = "agent_task"
				if p, ok := it.ToolInput["prompt"].(string); ok && p != "" {
					if len(p) > 40 {
						p = p[:40] + "..."
					}
					displayName += ": " + p
				}
			}
			line := fmt.Sprintf("  %-8s %-14s %-9s %s", id, displayName, it.Status, it.ScheduledFor.Local().Format("2006-01-02 15:04"))
			lines = append(lines, FooterMeta.Render(line))
		}
		return m, PrintToScrollback(strings.Join(lines, "\n"))
	case "cancel":
		if len(args) < 2 {
			return m, PrintToScrollback(m.renderError("Usage: /schedule cancel <id>"))
		}
		if err := m.Store.CancelScheduledToolJob(args[1]); err != nil {
			return m, PrintToScrollback(m.renderError("Failed to cancel job: " + err.Error()))
		}
		return m, PrintToScrollback(WelcomeStyle.Render("Canceled scheduled job: " + args[1]))
	case "add":
		if len(args) < 4 {
			return m, PrintToScrollback(m.renderError("Usage: /schedule add <tool> <HH:MM|RFC3339> <json> [--daily|--hourly]"))
		}
		toolName := tools.NormalizeToolName(args[1])
		if _, ok := tools.FindTool(toolName); !ok {
			return m, PrintToScrollback(m.renderError("Unknown tool: " + toolName))
		}
		scheduledFor, err := tools.ParseScheduleTime(args[2], time.Now())
		if err != nil {
			return m, PrintToScrollback(m.renderError(err.Error()))
		}
		recurrence := "once"
		rawTail := strings.TrimSpace(strings.Join(args[3:], " "))
		if strings.HasSuffix(rawTail, " --daily") {
			recurrence = "daily"
			rawTail = strings.TrimSpace(strings.TrimSuffix(rawTail, " --daily"))
		} else if strings.HasSuffix(rawTail, " --hourly") {
			recurrence = "hourly"
			rawTail = strings.TrimSpace(strings.TrimSuffix(rawTail, " --hourly"))
		}
		var input map[string]any
		if err := json.Unmarshal([]byte(rawTail), &input); err != nil {
			return m, PrintToScrollback(m.renderError("Invalid JSON tool input: " + err.Error()))
		}
		id, err := m.Store.CreateScheduledToolJob(toolName, input, scheduledFor, recurrence)
		if err != nil {
			return m, PrintToScrollback(m.renderError("Failed to schedule job: " + err.Error()))
		}
		return m, PrintToScrollback(WelcomeStyle.Render(
			fmt.Sprintf("Scheduled job %s: %s at %s (%s)", id[:8], toolName, scheduledFor.Local().Format("2006-01-02 15:04"), recurrence),
		))
	case "add-task":
		if len(args) < 3 {
			return m, PrintToScrollback(m.renderError("Usage: /schedule add-task <HH:MM|RFC3339> <prompt> [--daily|--hourly]"))
		}
		scheduledFor, err := tools.ParseScheduleTime(args[1], time.Now())
		if err != nil {
			return m, PrintToScrollback(m.renderError(err.Error()))
		}
		recurrence := "once"
		rawTail := strings.TrimSpace(strings.Join(args[2:], " "))
		if strings.HasSuffix(rawTail, " --daily") {
			recurrence = "daily"
			rawTail = strings.TrimSpace(strings.TrimSuffix(rawTail, " --daily"))
		} else if strings.HasSuffix(rawTail, " --hourly") {
			recurrence = "hourly"
			rawTail = strings.TrimSpace(strings.TrimSuffix(rawTail, " --hourly"))
		}
		if strings.TrimSpace(rawTail) == "" {
			return m, PrintToScrollback(m.renderError("prompt is required"))
		}
		input := map[string]any{"prompt": rawTail}
		id, err := m.Store.CreateScheduledToolJob(tools.AgentTaskToolName, input, scheduledFor, recurrence)
		if err != nil {
			return m, PrintToScrollback(m.renderError("Failed to schedule task: " + err.Error()))
		}
		return m, PrintToScrollback(WelcomeStyle.Render(
			fmt.Sprintf("Scheduled agent task %s at %s (%s)", id[:8], scheduledFor.Local().Format("2006-01-02 15:04"), recurrence),
		))
	default:
		return m, PrintToScrollback(m.renderError("Usage: /schedule [add|add-task|list|cancel]"))
	}
}
