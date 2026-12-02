// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package agent

import (
	"sort"
	"time"

	"github.com/batalabs/muxd/internal/tools"
)

// PipelineTaskStatus is one task's state in an EventPipelineProgress
// snapshot. It leaves out the task's output, which only the parent model
// needs.
type PipelineTaskStatus struct {
	ID          string
	Description string
	Status      string        // pending, running, done, failed, timed_out, canceled, skipped
	Activity    string        // what a running sub-agent is doing, e.g. "Reading store.go"
	Elapsed     time.Duration // run time; for a running task, the time so far
	Error       string        // why a task failed, timed out or was canceled
	DependsOn   []string
}

// pipelineProgressEmitter returns the parallel tool's progress callback for
// one turn: each snapshot becomes an EventPipelineProgress on the turn's own
// event stream, so it reaches whichever client follows that session.
func pipelineProgressEmitter(onEvent EventFunc) func(map[string]*tools.PipelineResultInfo, map[string][]string) {
	return func(results map[string]*tools.PipelineResultInfo, deps map[string][]string) {
		onEvent(Event{Kind: EventPipelineProgress, Pipeline: pipelineTaskStatuses(results, deps)})
	}
}

// pipelineTaskStatuses converts a progress snapshot to task states sorted by
// task ID.
func pipelineTaskStatuses(results map[string]*tools.PipelineResultInfo, deps map[string][]string) []PipelineTaskStatus {
	out := make([]PipelineTaskStatus, 0, len(results))
	for id, r := range results {
		st := PipelineTaskStatus{
			ID:          id,
			Description: r.Description,
			Status:      r.Status,
			Activity:    r.Activity,
			Elapsed:     r.Duration,
			DependsOn:   append([]string(nil), deps[id]...),
		}
		if r.Err != nil {
			st.Error = r.Err.Error()
		}
		out = append(out, st)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}
