// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/batalabs/muxd/internal/sse"
	"github.com/batalabs/muxd/internal/tools"
)

// PipelineProgressMsg carries a snapshot of pipeline task results and
// the dependency map, from the worker's "pipeline_progress" events.
type PipelineProgressMsg struct {
	Results map[string]*tools.PipelineResultInfo
	Deps    map[string][]string
}

// pipelineProgressMsg converts the tasks of a "pipeline_progress" event.
func pipelineProgressMsg(tasks []sse.PipelineTask) PipelineProgressMsg {
	msg := PipelineProgressMsg{
		Results: make(map[string]*tools.PipelineResultInfo, len(tasks)),
		Deps:    make(map[string][]string, len(tasks)),
	}
	for _, t := range tasks {
		r := &tools.PipelineResultInfo{
			ID:          t.ID,
			Description: t.Description,
			Status:      t.Status,
			Activity:    t.Activity,
			Duration:    time.Duration(t.ElapsedMs) * time.Millisecond,
		}
		if t.Error != "" {
			r.Err = errors.New(t.Error)
		}
		msg.Results[t.ID] = r
		msg.Deps[t.ID] = t.DependsOn
	}
	return msg
}

// pipelineStatusLabel is the word shown for a task state.
func pipelineStatusLabel(status string) string {
	switch status {
	case "pending":
		return "waiting"
	case "timed_out":
		return "timed out"
	}
	return status
}

// shortPipelineError trims a task error to one short line.
func shortPipelineError(err error) string {
	s := strings.Join(strings.Fields(err.Error()), " ")
	if r := []rune(s); len(r) > 60 {
		s = string(r[:60]) + "..."
	}
	return s
}

// pipelineStatusIcon returns the status icon for a task.
// When spinnerFrame is non-empty, running tasks show the spinner.
func pipelineStatusIcon(status, spinnerFrame string) string {
	switch status {
	case "done":
		return "✓"
	case "running":
		if spinnerFrame != "" {
			return spinnerFrame
		}
		return "●"
	case "failed":
		return "✗"
	case "timed_out":
		return "⧖"
	case "canceled":
		return "■"
	case "skipped":
		return "⊘"
	default:
		return "○"
	}
}

// isLinearChain returns true when the tasks form a simple linear chain
// (each task has at most one dependency and at most one dependent).
func isLinearChain(deps map[string][]string) bool {
	for _, depList := range deps {
		if len(depList) > 1 {
			return false
		}
	}
	return true
}

// topoOrder returns task IDs in topological order (roots first).
// Ties between tasks at the same depth are kept in insertion order.
func topoOrder(results map[string]*tools.PipelineResultInfo, deps map[string][]string) []string {
	// Build dependents map (reverse of deps).
	dependents := make(map[string][]string)
	inDegree := make(map[string]int)
	for id := range results {
		inDegree[id] = len(deps[id])
	}
	for id, depList := range deps {
		for _, d := range depList {
			dependents[d] = append(dependents[d], id)
		}
	}

	var queue []string
	for id := range results {
		if inDegree[id] == 0 {
			queue = append(queue, id)
		}
	}
	sort.Strings(queue)

	var order []string
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		order = append(order, cur)
		var next []string
		for _, dep := range dependents[cur] {
			inDegree[dep]--
			if inDegree[dep] == 0 {
				next = append(next, dep)
			}
		}
		sort.Strings(next)
		queue = append(queue, next...)
	}
	return order
}

// RenderPipelineDAGWithSpinner renders a pipeline progress snapshot for
// the transcript.
//
// Compact mode (linear chain, 2-3 tasks):
//
//	⚡ Pipeline
//	[✓ first] ──▶ [● second] ──▶ [○ third]
//
// Full mode (4+ tasks or branching):
// A list with status icons, durations, and dependency arrows.
// spinnerFrame is shown for running tasks (empty string = static ● icon).
func RenderPipelineDAGWithSpinner(results map[string]*tools.PipelineResultInfo, deps map[string][]string, width int, spinnerFrame string) string {
	if width < 20 {
		width = 80
	}

	order := topoOrder(results, deps)
	if len(order) == 0 {
		return FooterHead.Render("⚡ Pipeline") + "\n" + FooterMeta.Render("(no tasks)")
	}

	compact := len(order) <= 3 && isLinearChain(deps)

	var sb strings.Builder

	sb.WriteString(FooterHead.Render("⚡ Pipeline"))
	sb.WriteString("\n")

	if compact {
		var parts []string
		for _, id := range order {
			r := results[id]
			icon := pipelineStatusIcon(r.Status, spinnerFrame)
			label := fmt.Sprintf("%s %s", icon, r.Description)
			if r.Duration > 0 {
				label += fmt.Sprintf(" %.0fs", r.Duration.Seconds())
			}
			parts = append(parts, "["+label+"]")
		}
		line := strings.Join(parts, " \u2500\u2500\u25b6 ")
		if len(line) > width-2 {
			for i, p := range parts {
				if i > 0 {
					sb.WriteString("\n  \u2514\u2500\u25b6 ")
				}
				sb.WriteString(p)
			}
		} else {
			sb.WriteString(line)
		}
		sb.WriteString("\n")
	} else {
		for _, id := range order {
			r := results[id]
			icon := pipelineStatusIcon(r.Status, spinnerFrame)
			line := fmt.Sprintf("  %s %-30s [%s]", icon, r.Description, pipelineStatusLabel(r.Status))
			if r.Duration > 0 {
				line += fmt.Sprintf(" %.1fs", r.Duration.Seconds())
			}
			if r.Activity != "" && r.Status == "running" {
				line += "  " + FooterMeta.Render(r.Activity)
			}
			if r.Err != nil && r.Status != "running" {
				line += "  " + FooterMeta.Render(shortPipelineError(r.Err))
			}
			if len(deps[id]) > 0 {
				line += "  \u2190 " + strings.Join(deps[id], ", ")
			}
			sb.WriteString(line)
			sb.WriteString("\n")
		}
		// Legend
		sb.WriteString(FooterMeta.Render("  ○ waiting  ● running  ✓ done  ✗ failed  ⧖ timed out  ■ canceled  ⊘ skipped"))
		sb.WriteString("\n")
	}

	return sb.String()
}
