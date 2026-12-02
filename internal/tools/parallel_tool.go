// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tools

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/batalabs/muxd/internal/provider"
)

// ---------------------------------------------------------------------------
// parallel
// ---------------------------------------------------------------------------

// maxTaskOutput caps how much of each finished task's output the parallel
// tool returns to the parent model.
const maxTaskOutput = 8 * 1024

func parallelToolDef() ToolDef {
	return ToolDef{
		Spec: provider.ToolSpec{
			Name: "parallel",
			Description: "Run multiple independent subtasks concurrently as a DAG pipeline. " +
				"Each task is executed by a sub-agent. Tasks with depends_on run after their " +
				"dependencies complete. Max 8 tasks, max 4 dependency layers. Use this when " +
				"you have multiple independent subtasks that can be parallelised for speed.",
			Properties: map[string]provider.ToolProp{
				"tasks": {
					Type: "array",
					Description: "Array of task objects. Each task: " +
						"id (string, unique), description (string, short 3-5 words), " +
						"prompt (string, detailed instructions for the sub-agent), " +
						"depends_on (array of task IDs that must complete first, optional).",
				},
			},
			Required: []string{"tasks"},
		},
		Execute: func(input map[string]any, ctx *ToolContext) (string, error) {
			if ctx == nil || ctx.RunPipeline == nil {
				return "", fmt.Errorf("pipeline not available")
			}

			// Marshal/unmarshal tasks through JSON to normalise the input
			// (the LLM provides map[string]any, we need []PipelineTaskInput).
			rawTasks, ok := input["tasks"]
			if !ok {
				return "", fmt.Errorf("tasks is required")
			}
			b, err := json.Marshal(rawTasks)
			if err != nil {
				return "", fmt.Errorf("encoding tasks: %w", err)
			}
			var tasks []PipelineTaskInput
			if err := json.Unmarshal(b, &tasks); err != nil {
				return "", fmt.Errorf("decoding tasks: %w", err)
			}
			if len(tasks) == 0 {
				return "", fmt.Errorf("tasks must not be empty")
			}

			results, runErr := ctx.RunPipeline(ctx.Ctx, tasks, ctx.PipelineProgress)
			if results == nil {
				if runErr == nil {
					runErr = fmt.Errorf("pipeline returned no results")
				}
				return "", fmt.Errorf("pipeline failed: %w", runErr)
			}
			out := formatPipelineResults(tasks, results)
			// A canceled turn ends here; otherwise failed and timed-out tasks
			// are reported in the output next to the finished ones.
			if ctx.Ctx != nil && ctx.Ctx.Err() != nil {
				return "", fmt.Errorf("pipeline canceled: %w\n%s", ctx.Ctx.Err(), out)
			}
			return out, nil
		},
	}
}

// formatPipelineResults renders every task's outcome for the parent model:
// a finished task's output, and why any other task did not finish.
func formatPipelineResults(tasks []PipelineTaskInput, results map[string]*PipelineResultInfo) string {
	finished := 0
	for _, t := range tasks {
		if r, ok := results[t.ID]; ok && r.Status == "done" {
			finished++
		}
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "Pipeline results (%d of %d tasks done):\n", finished, len(tasks))
	for _, t := range tasks {
		r, ok := results[t.ID]
		if !ok {
			continue
		}
		fmt.Fprintf(&sb, "%s %s [%s]", statusIcon(r.Status), t.Description, r.Status)
		if r.Duration > 0 {
			fmt.Fprintf(&sb, " (%.1fs)", r.Duration.Seconds())
		}
		sb.WriteString("\n")
		switch {
		case r.Status == "done" && r.Output != "":
			for _, line := range strings.Split(truncateTaskOutput(r.Output), "\n") {
				sb.WriteString("  " + line + "\n")
			}
		case r.Status == "skipped":
			sb.WriteString("  Not started: a task it depends on did not finish.\n")
		case r.Err != nil:
			sb.WriteString("  Error: " + r.Err.Error() + "\n")
		}
	}
	return sb.String()
}

// truncateTaskOutput caps out at maxTaskOutput bytes without splitting a
// UTF-8 character.
func truncateTaskOutput(out string) string {
	if len(out) <= maxTaskOutput {
		return out
	}
	cut := maxTaskOutput
	for cut > 0 && !utf8.RuneStart(out[cut]) {
		cut--
	}
	return out[:cut] + "\n... (task output truncated)"
}

// statusIcon returns a single-character status icon for a pipeline task.
func statusIcon(status string) string {
	switch status {
	case "done":
		return "✓"
	case "running":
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
