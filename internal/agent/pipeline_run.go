// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package agent

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// completionMsg carries the result of a single task back to the coordinator.
type completionMsg struct {
	id       string
	output   string
	err      error
	ctxErr   error // the task context's error when the sub-agent returned
	duration time.Duration
}

// pipelineRun is the coordinator state of one Run. Only the goroutine
// running Run touches its fields; task goroutines talk to it through done
// and expired, both buffered so a send never blocks.
type pipelineRun struct {
	p        *Pipeline
	ctx      context.Context // the pipeline's context, with its overall limit
	spawn    SpawnFunc
	inDegree map[string]int
	running  map[string]context.CancelFunc
	timers   []*time.Timer
	done     chan completionMsg
	expired  chan string
	firstErr error
}

// Run executes the pipeline, starting each task once its dependencies are
// done. It returns the results of every task, finished or not.
//
// A task that fails or times out does not stop the others: only the tasks
// that depend on it are skipped. Each task runs under the task time limit
// and the whole pipeline under the overall limit; a task still running at
// either limit is stopped and reported as timed out. When ctx is canceled,
// running tasks are stopped and reported as canceled. Run waits at most
// stopGrace for stopped sub-agents to return, and sends no progress after
// it returns.
//
// The error is ctx's error when ctx was canceled, otherwise the first task
// failure or time limit hit, or nil when every task finished.
func (p *Pipeline) Run(ctx context.Context, spawn SpawnFunc) (map[string]*PipelineResult, error) {
	defer p.close()
	runCtx, cancel := withOptionalTimeout(ctx, p.timeout)
	defer cancel()

	total := len(p.tasks)
	r := &pipelineRun{
		p:        p,
		ctx:      runCtx,
		spawn:    spawn,
		inDegree: make(map[string]int, total),
		running:  make(map[string]context.CancelFunc, total),
		done:     make(chan completionMsg, total),
		expired:  make(chan string, total),
	}
	defer r.stopTimers()
	for _, t := range p.tasks {
		r.inDegree[t.ID] = len(t.DependsOn)
	}

	if err := ctx.Err(); err != nil {
		r.skipPending()
		return p.copyResults(), err
	}
	for _, t := range p.tasks {
		if r.inDegree[t.ID] == 0 {
			r.launch(t.ID)
		}
	}

	var heartbeat <-chan time.Time
	if p.heartbeat > 0 {
		ticker := time.NewTicker(p.heartbeat)
		defer ticker.Stop()
		heartbeat = ticker.C
	}
	for len(r.running) > 0 {
		select {
		case msg := <-r.done:
			r.complete(msg)
		case id := <-r.expired:
			r.expire(id)
		case <-heartbeat:
			p.emitProgress()
		case <-runCtx.Done():
			r.stop()
			return p.copyResults(), r.stopErr(ctx)
		}
	}
	r.skipPending()
	return p.copyResults(), r.firstErr
}

// launch starts a sub-agent for task id under its own time limit.
func (r *pipelineRun) launch(id string) {
	p := r.p
	task := p.taskMap[id]
	prompt := p.buildPrompt(task)
	taskCtx, cancel := withOptionalTimeout(r.ctx, p.taskTimeout)
	if p.taskTimeout > 0 {
		// Backstop for a sub-agent that ignores its context: report the
		// task once the limit and the grace have both passed.
		r.timers = append(r.timers, time.AfterFunc(p.taskTimeout+p.stopGrace, func() { r.expired <- id }))
	}
	r.running[id] = cancel

	start := time.Now()
	p.mu.Lock()
	p.results[id].Status = taskRunning
	p.startedAt[id] = start
	p.mu.Unlock()
	p.emitProgress()

	onActivity := func(activity string) {
		p.mu.Lock()
		res := p.results[id]
		changed := res.Status == taskRunning && res.Activity != activity
		if changed {
			res.Activity = activity
		}
		p.mu.Unlock()
		if changed {
			p.emitActivity()
		}
	}
	go func() {
		output, err := r.spawn(taskCtx, task.Description, prompt, onActivity)
		r.done <- completionMsg{id: id, output: output, err: err, ctxErr: taskCtx.Err(), duration: time.Since(start)}
	}()
}

// complete records a finished sub-agent and starts or skips its dependents.
// A message for a task already reported (expired) is ignored.
func (r *pipelineRun) complete(msg completionMsg) {
	cancel, ok := r.running[msg.id]
	if !ok {
		return
	}
	delete(r.running, msg.id)
	cancel()

	status, err := taskDone, error(nil)
	switch {
	case msg.ctxErr != nil:
		status, err = r.stoppedStatus(msg.ctxErr)
	case msg.err != nil:
		status, err = taskFailed, msg.err
	}
	r.finish(msg.id, status, msg.output, err, msg.duration)

	if status != taskDone {
		r.skipDependents(msg.id)
		return
	}
	if r.ctx.Err() != nil {
		return
	}
	for _, depID := range r.p.dependents[msg.id] {
		r.inDegree[depID]--
		if r.inDegree[depID] == 0 {
			r.launch(depID)
		}
	}
}

// expire reports a task whose sub-agent did not return within its limit
// plus the grace. The sub-agent's context is already done; its late result
// is ignored.
func (r *pipelineRun) expire(id string) {
	cancel, ok := r.running[id]
	if !ok {
		return
	}
	delete(r.running, id)
	cancel()
	r.finish(id, taskTimedOut, "", r.taskLimitErr(), r.elapsed(id))
	r.skipDependents(id)
}

// stop handles the end of the pipeline's context: the turn was canceled or
// the overall limit passed. Running sub-agents are already canceled through
// their contexts; stop waits up to stopGrace for them, then reports the
// rest without their results.
func (r *pipelineRun) stop() {
	grace := time.NewTimer(r.p.stopGrace)
	defer grace.Stop()
	for len(r.running) > 0 {
		select {
		case msg := <-r.done:
			r.complete(msg)
		case <-grace.C:
			status, err := r.stoppedStatus(r.ctx.Err())
			for id, cancel := range r.running {
				cancel()
				r.finish(id, status, "", err, r.elapsed(id))
			}
			clear(r.running)
		}
	}
	r.skipPending()
}

// stoppedStatus classifies a sub-agent stopped by its context: the task
// limit, the pipeline limit, or a cancel of the turn.
func (r *pipelineRun) stoppedStatus(ctxErr error) (string, error) {
	if !errors.Is(ctxErr, context.DeadlineExceeded) {
		return taskCanceled, context.Canceled
	}
	if r.ctx.Err() != nil {
		return taskTimedOut, r.pipelineLimitErr()
	}
	return taskTimedOut, r.taskLimitErr()
}

// stopErr is Run's error after the pipeline's context ended.
func (r *pipelineRun) stopErr(parent context.Context) error {
	if err := parent.Err(); err != nil {
		return err
	}
	return r.pipelineLimitErr()
}

func (r *pipelineRun) taskLimitErr() error {
	return fmt.Errorf("task did not finish within its %s time limit", r.p.taskTimeout)
}

func (r *pipelineRun) pipelineLimitErr() error {
	return fmt.Errorf("pipeline did not finish within its %s time limit", r.p.timeout)
}

// finish records a task's terminal state and sends progress.
func (r *pipelineRun) finish(id, status, output string, err error, d time.Duration) {
	if err != nil && r.firstErr == nil && status != taskCanceled {
		r.firstErr = fmt.Errorf("task %q: %w", id, err)
	}
	p := r.p
	p.mu.Lock()
	res := p.results[id]
	res.Status = status
	res.Output = output
	res.Err = err
	res.Duration = d
	if status != taskRunning {
		res.Activity = ""
	}
	p.mu.Unlock()
	p.emitProgress()
}

// skipDependents marks every pending task that depends, directly or not, on
// id as skipped: it can never start.
func (r *pipelineRun) skipDependents(id string) {
	p := r.p
	queue := append([]string(nil), p.dependents[id]...)
	p.mu.Lock()
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if res := p.results[cur]; res.Status == taskPending {
			res.Status = taskSkipped
			queue = append(queue, p.dependents[cur]...)
		}
	}
	p.mu.Unlock()
	p.emitProgress()
}

// skipPending marks every task that never started as skipped.
func (r *pipelineRun) skipPending() {
	p := r.p
	p.mu.Lock()
	for _, res := range p.results {
		if res.Status == taskPending {
			res.Status = taskSkipped
		}
	}
	p.mu.Unlock()
}

func (r *pipelineRun) elapsed(id string) time.Duration {
	r.p.mu.Lock()
	defer r.p.mu.Unlock()
	return time.Since(r.p.startedAt[id])
}

func (r *pipelineRun) stopTimers() {
	for _, t := range r.timers {
		t.Stop()
	}
}

// withOptionalTimeout is context.WithTimeout, or context.WithCancel when d
// is not positive.
func withOptionalTimeout(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	if d > 0 {
		return context.WithTimeout(ctx, d)
	}
	return context.WithCancel(ctx)
}
