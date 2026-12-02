// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package daemon

import "github.com/batalabs/muxd/internal/agent"

// pipelineTaskData is one task in a "pipeline_progress" event.
type pipelineTaskData struct {
	ID          string   `json:"id"`
	Description string   `json:"description"`
	Status      string   `json:"status"`
	Activity    string   `json:"activity,omitempty"`
	ElapsedMs   int64    `json:"elapsed_ms"`
	Error       string   `json:"error,omitempty"`
	DependsOn   []string `json:"depends_on,omitempty"`
}

// pipelineProgressEvent maps a parallel tool progress snapshot to the
// session's "pipeline_progress" event: {"tasks":[...]}, one entry per
// sub-agent task with its state, elapsed time and current activity. Task
// outputs are not sent; the parent model receives them in the tool result.
func pipelineProgressEvent(tasks []agent.PipelineTaskStatus) BroadcastEvent {
	data := make([]pipelineTaskData, len(tasks))
	for i, t := range tasks {
		data[i] = pipelineTaskData{
			ID:          t.ID,
			Description: t.Description,
			Status:      t.Status,
			Activity:    t.Activity,
			ElapsedMs:   t.Elapsed.Milliseconds(),
			Error:       t.Error,
			DependsOn:   t.DependsOn,
		}
	}
	return BroadcastEvent{Type: "pipeline_progress", Data: map[string]any{"tasks": data}}
}
