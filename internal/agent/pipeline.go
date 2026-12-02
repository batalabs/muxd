// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package agent

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/batalabs/muxd/internal/tools"
)

// ---------------------------------------------------------------------------
// Types
// ---------------------------------------------------------------------------

// PipelineTask describes a single unit of work in a parallel pipeline.
type PipelineTask struct {
	ID          string   `json:"id"`
	Description string   `json:"description"`
	Prompt      string   `json:"prompt"`
	DependsOn   []string `json:"depends_on,omitempty"`
}

// PipelineResult holds the outcome of a single task execution.
type PipelineResult struct {
	ID          string
	Description string
	Output      string
	Status      string // one of the task* status constants
	Activity    string // current tool/action
	Err         error
	Duration    time.Duration // run time; for a running task, the time so far
}

// Task states reported in pipeline progress and results.
const (
	taskPending  = "pending"   // waiting for its dependencies
	taskRunning  = "running"   // a sub-agent is working on it
	taskDone     = "done"      // finished with output
	taskFailed   = "failed"    // the sub-agent returned an error
	taskTimedOut = "timed_out" // hit the task or pipeline time limit
	taskCanceled = "canceled"  // the turn was canceled while it ran
	taskSkipped  = "skipped"   // never started: a dependency did not finish, or the run stopped
)

// Default pipeline limits. A sub-agent that has not finished by then is
// stopped and reported as timed out, so a stuck model call or tool cannot
// hold the parent turn open indefinitely.
const (
	DefaultPipelineTaskTimeout = 10 * time.Minute
	DefaultPipelineTimeout     = 30 * time.Minute
)

// pipelineStopGrace is how long Run waits for stopped sub-agents to return
// before it reports them and returns anyway. It is well inside the worker's
// cancel wait, so a canceled turn stops in time.
const pipelineStopGrace = 2 * time.Second

// pipelineHeartbeat is how often Run re-sends progress while tasks run, so
// clients see elapsed times advance even when no task changes state.
const pipelineHeartbeat = 5 * time.Second

// pipelineActivityInterval limits how often activity-only changes are sent.
const pipelineActivityInterval = time.Second

// SpawnFunc is called by the pipeline engine to execute a task. The
// sub-agent must stop when ctx is done; ctx carries the task's time limit.
// The activity callback should be called with a short description of what
// the sub-agent is currently doing (e.g. "Reading store.go").
type SpawnFunc func(ctx context.Context, description, prompt string, onActivity func(string)) (string, error)

// ProgressFunc is called after every status change with a snapshot of all
// current results and the dependency map.
type ProgressFunc func(results map[string]*PipelineResult, deps map[string][]string)

// Pipeline is a validated DAG of tasks that can be executed concurrently.
type Pipeline struct {
	tasks      []PipelineTask
	taskMap    map[string]PipelineTask
	deps       map[string][]string // task ID -> IDs it depends on
	dependents map[string][]string // task ID -> IDs that depend on it
	results    map[string]*PipelineResult
	startedAt  map[string]time.Time
	mu         sync.Mutex
	onProgress ProgressFunc

	// Limits; zero means none. NewPipeline sets the defaults.
	taskTimeout time.Duration
	timeout     time.Duration
	stopGrace   time.Duration
	heartbeat   time.Duration

	emitMu   sync.Mutex // serializes onProgress calls
	lastEmit time.Time
	closed   bool // set when Run returns; no progress is sent after
}

// ---------------------------------------------------------------------------
// NewPipeline — validation
// ---------------------------------------------------------------------------

// SetLimits sets the per-task and whole-pipeline time limits. A zero or
// negative value removes that limit.
func (p *Pipeline) SetLimits(task, total time.Duration) {
	p.taskTimeout = max(task, 0)
	p.timeout = max(total, 0)
}

// NewPipeline validates the task DAG and returns a ready-to-run Pipeline.
// Validation rules:
//   - At least 2 tasks
//   - At most 8 tasks
//   - No duplicate IDs
//   - All depends_on entries reference existing task IDs
//   - No cycles (Kahn's algorithm)
//   - Maximum depth of 4 topological layers
func NewPipeline(tasks []PipelineTask, onProgress ProgressFunc) (*Pipeline, error) {
	if len(tasks) < 2 {
		return nil, fmt.Errorf("at least 2 tasks required")
	}
	if len(tasks) > 8 {
		return nil, fmt.Errorf("maximum 8 tasks allowed")
	}

	// Build task map; detect duplicates.
	taskMap := make(map[string]PipelineTask, len(tasks))
	for _, t := range tasks {
		if _, exists := taskMap[t.ID]; exists {
			return nil, fmt.Errorf("duplicate task ID: %q", t.ID)
		}
		taskMap[t.ID] = t
	}

	// Validate dependency references.
	deps := make(map[string][]string, len(tasks))
	dependents := make(map[string][]string, len(tasks))
	for _, t := range tasks {
		deps[t.ID] = append([]string(nil), t.DependsOn...)
		for _, dep := range t.DependsOn {
			if _, ok := taskMap[dep]; !ok {
				return nil, fmt.Errorf("unknown dependency %q in task %q", dep, t.ID)
			}
			dependents[dep] = append(dependents[dep], t.ID)
		}
	}

	// Kahn's algorithm: cycle detection + topological layer computation.
	inDegree := make(map[string]int, len(tasks))
	for _, t := range tasks {
		inDegree[t.ID] = len(t.DependsOn)
	}

	queue := []string{}
	for _, t := range tasks {
		if inDegree[t.ID] == 0 {
			queue = append(queue, t.ID)
		}
	}

	depth := 0
	processed := 0
	for len(queue) > 0 {
		depth++
		if depth > 4 {
			return nil, fmt.Errorf("maximum depth of 4 layers exceeded")
		}
		next := []string{}
		for _, id := range queue {
			processed++
			for _, dep := range dependents[id] {
				inDegree[dep]--
				if inDegree[dep] == 0 {
					next = append(next, dep)
				}
			}
		}
		queue = next
	}

	if processed != len(tasks) {
		return nil, fmt.Errorf("cycle detected in task dependencies")
	}

	// Initialize results.
	results := make(map[string]*PipelineResult, len(tasks))
	for _, t := range tasks {
		results[t.ID] = &PipelineResult{
			ID:          t.ID,
			Description: t.Description,
			Status:      taskPending,
		}
	}

	return &Pipeline{
		tasks:       tasks,
		taskMap:     taskMap,
		deps:        deps,
		dependents:  dependents,
		results:     results,
		startedAt:   make(map[string]time.Time, len(tasks)),
		onProgress:  onProgress,
		taskTimeout: DefaultPipelineTaskTimeout,
		timeout:     DefaultPipelineTimeout,
		stopGrace:   pipelineStopGrace,
		heartbeat:   pipelineHeartbeat,
	}, nil
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

// buildPrompt constructs the augmented prompt for a task by injecting outputs
// from all predecessor tasks that have completed.
func (p *Pipeline) buildPrompt(task PipelineTask) string {
	p.mu.Lock()
	defer p.mu.Unlock()

	if len(task.DependsOn) == 0 {
		return task.Prompt
	}

	var sb strings.Builder
	for _, depID := range task.DependsOn {
		r := p.results[depID]
		if r == nil || r.Status != taskDone {
			continue
		}
		dep := p.taskMap[depID]
		fmt.Fprintf(&sb, "[Context from completed task %q (%s)]\n%s\n\n",
			dep.Description, r.Duration.Round(time.Millisecond), r.Output)
	}
	fmt.Fprintf(&sb, "[Your task]\n%s", task.Prompt)
	return sb.String()
}

// emitProgress sends a snapshot of current results to the progress callback.
// It sends nothing once Run has returned.
func (p *Pipeline) emitProgress() {
	if p.onProgress == nil {
		return
	}
	p.emitMu.Lock()
	defer p.emitMu.Unlock()
	if p.closed {
		return
	}
	p.lastEmit = time.Now()
	p.onProgress(p.copyResults(), p.copyDeps())
}

// emitActivity sends progress for an activity-only change, at most once per
// pipelineActivityInterval; the heartbeat carries anything skipped.
func (p *Pipeline) emitActivity() {
	p.emitMu.Lock()
	recent := time.Since(p.lastEmit) < pipelineActivityInterval
	p.emitMu.Unlock()
	if !recent {
		p.emitProgress()
	}
}

// close sends the final snapshot and stops further progress.
func (p *Pipeline) close() {
	p.emitProgress()
	p.emitMu.Lock()
	p.closed = true
	p.emitMu.Unlock()
}

// copyDeps returns a copy of the dependency map.
func (p *Pipeline) copyDeps() map[string][]string {
	out := make(map[string][]string, len(p.deps))
	for k, v := range p.deps {
		out[k] = append([]string(nil), v...)
	}
	return out
}

// copyResults returns a copy of the results map with copied structs. A
// running task's Duration is its time so far.
func (p *Pipeline) copyResults() map[string]*PipelineResult {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make(map[string]*PipelineResult, len(p.results))
	for id, r := range p.results {
		cp := *r
		if cp.Status == taskRunning {
			cp.Duration = time.Since(p.startedAt[id])
		}
		out[id] = &cp
	}
	return out
}

// ---------------------------------------------------------------------------
// Type conversion helpers
// ---------------------------------------------------------------------------

// convertPipelineResults converts internal PipelineResult map to the
// tools-layer PipelineResultInfo map used across the package boundary.
func convertPipelineResults(results map[string]*PipelineResult) map[string]*tools.PipelineResultInfo {
	if results == nil {
		return nil
	}
	out := make(map[string]*tools.PipelineResultInfo, len(results))
	for id, r := range results {
		out[id] = &tools.PipelineResultInfo{
			ID:          r.ID,
			Description: r.Description,
			Output:      r.Output,
			Status:      r.Status,
			Activity:    r.Activity,
			Duration:    r.Duration,
			Err:         r.Err,
		}
	}
	return out
}
