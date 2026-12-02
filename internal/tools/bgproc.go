// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tools

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/batalabs/muxd/internal/provider"
)

const bgMaxOutput = 512 * 1024

// BackgroundJob tracks a long-running shell command.
type BackgroundJob struct {
	ID        string
	Command   string
	StartedAt time.Time
	cmd       *exec.Cmd
	tmpPath   string
	done      bool
	exitErr   string
	mu        sync.Mutex
}

// BackgroundRegistry holds running background jobs for a session.
type BackgroundRegistry struct {
	mu   sync.Mutex
	jobs map[string]*BackgroundJob
	seq  int
}

// NewBackgroundRegistry creates an empty job registry.
func NewBackgroundRegistry() *BackgroundRegistry {
	return &BackgroundRegistry{jobs: make(map[string]*BackgroundJob)}
}

// Start launches a shell command in the background.
func (r *BackgroundRegistry) Start(command, cwd string) (string, error) {
	r.mu.Lock()
	r.seq++
	id := fmt.Sprintf("bg-%d", r.seq)
	r.mu.Unlock()

	tmpFile, err := os.CreateTemp("", "muxd-bg-*.txt")
	if err != nil {
		return "", fmt.Errorf("creating temp file: %w", err)
	}
	tmpPath := tmpFile.Name()

	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		if needsPosixShell(command) {
			if _, err := exec.LookPath("bash"); err == nil {
				cmd = exec.Command("bash", "-lc", command)
			} else if _, err := exec.LookPath("sh"); err == nil {
				cmd = exec.Command("sh", "-c", command)
			}
		}
		if cmd == nil {
			cmd = exec.Command("cmd", "/C", command)
		}
	} else {
		cmd = exec.Command("sh", "-c", command)
	}
	if cwd != "" {
		cmd.Dir = cwd
	}
	sanitizeEnv(cmd)
	setProcGroup(cmd)
	cmd.Stdout = tmpFile
	cmd.Stderr = tmpFile

	job := &BackgroundJob{
		ID:        id,
		Command:   command,
		StartedAt: time.Now(),
		cmd:       cmd,
		tmpPath:   tmpPath,
	}
	if err := cmd.Start(); err != nil {
		tmpFile.Close()
		os.Remove(tmpPath)
		return "", fmt.Errorf("starting command: %w", err)
	}
	tmpFile.Close()

	r.mu.Lock()
	r.jobs[id] = job
	r.mu.Unlock()

	go func() {
		err := cmd.Wait()
		job.mu.Lock()
		job.done = true
		if err != nil {
			job.exitErr = err.Error()
		}
		job.mu.Unlock()
	}()

	return id, nil
}

// Output returns accumulated stdout/stderr and whether the job is still running.
func (r *BackgroundRegistry) Output(id string, tailBytes int) (output string, running bool, exitInfo string, err error) {
	job, err := r.get(id)
	if err != nil {
		return "", false, "", err
	}
	job.mu.Lock()
	done := job.done
	exit := job.exitErr
	job.mu.Unlock()

	data, _ := os.ReadFile(job.tmpPath)
	if tailBytes > 0 && len(data) > tailBytes {
		data = data[len(data)-tailBytes:]
	}
	out := string(data)
	if len(out) > bgMaxOutput {
		out = out[len(out)-bgMaxOutput:]
	}
	if done {
		if exit != "" {
			return out, false, "exit: " + exit, nil
		}
		return out, false, "completed", nil
	}
	return out, true, "", nil
}

// Kill terminates a background job.
func (r *BackgroundRegistry) Kill(id string) error {
	job, err := r.get(id)
	if err != nil {
		return err
	}
	job.mu.Lock()
	if job.done {
		job.mu.Unlock()
		return fmt.Errorf("job %s already finished", id)
	}
	job.mu.Unlock()
	if job.cmd == nil {
		return fmt.Errorf("job %s has no process", id)
	}
	if job.cmd.Cancel != nil {
		return job.cmd.Cancel()
	}
	if job.cmd.Process != nil {
		return job.cmd.Process.Kill()
	}
	return fmt.Errorf("job %s process not found", id)
}

// BackgroundJobStatus is a JSON-serializable snapshot of a background job.
type BackgroundJobStatus struct {
	ID      string `json:"id"`
	Command string `json:"command"`
	Running bool   `json:"running"`
}

// ListRunning returns all jobs that have not finished yet.
func (r *BackgroundRegistry) ListRunning() []BackgroundJobStatus {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []BackgroundJobStatus
	for _, j := range r.jobs {
		j.mu.Lock()
		running := !j.done
		j.mu.Unlock()
		if !running {
			continue
		}
		out = append(out, BackgroundJobStatus{
			ID:      j.ID,
			Command: truncateLine(j.Command, 120),
			Running: true,
		})
	}
	return out
}

// List returns summaries of all jobs.
func (r *BackgroundRegistry) List() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var lines []string
	for _, j := range r.jobs {
		j.mu.Lock()
		status := "running"
		if j.done {
			status = "done"
		}
		j.mu.Unlock()
		lines = append(lines, fmt.Sprintf("%s [%s] %s", j.ID, status, truncateLine(j.Command, 80)))
	}
	return lines
}

func (r *BackgroundRegistry) get(id string) (*BackgroundJob, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	j, ok := r.jobs[id]
	if !ok {
		return nil, fmt.Errorf("unknown job id: %s", id)
	}
	return j, nil
}

func truncateLine(s string, n int) string {
	s = strings.ReplaceAll(s, "\n", " ")
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

func bashBackgroundTool() ToolDef {
	return ToolDef{
		Spec: provider.ToolSpec{
			Name:        "bash_background",
			Description: "Start a long-running shell command in the background. Returns a job id. Use bash_output to read output and bash_kill to stop. Use for dev servers, watch mode, or slow builds.",
			Properties: map[string]provider.ToolProp{
				"command": {Type: "string", Description: "Shell command to run in the background"},
			},
			Required: []string{"command"},
		},
		Execute: func(input map[string]any, ctx *ToolContext) (string, error) {
			command, ok := input["command"].(string)
			if !ok || command == "" {
				return "", fmt.Errorf("command is required")
			}
			if ctx == nil || ctx.Background == nil {
				return "", fmt.Errorf("background jobs not available")
			}
			cwd, _ := Getwd()
			if ctx.Cwd != "" {
				cwd = ctx.Cwd
			}
			id, err := ctx.Background.Start(command, cwd)
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("Started background job %s\ncommand: %s\nUse bash_output with job_id=%s to read output.", id, command, id), nil
		},
	}
}

func bashOutputTool() ToolDef {
	return ToolDef{
		Spec: provider.ToolSpec{
			Name:        "bash_output",
			Description: "Read output from a background job started with bash_background.",
			Properties: map[string]provider.ToolProp{
				"job_id":     {Type: "string", Description: "Job id returned by bash_background"},
				"tail_bytes": {Type: "integer", Description: "Only return the last N bytes of output (default: all, max 512KB)"},
			},
			Required: []string{"job_id"},
		},
		Execute: func(input map[string]any, ctx *ToolContext) (string, error) {
			jobID, _ := input["job_id"].(string)
			if jobID == "" {
				return "", fmt.Errorf("job_id is required")
			}
			if ctx == nil || ctx.Background == nil {
				return "", fmt.Errorf("background jobs not available")
			}
			tail := 0
			if v, ok := input["tail_bytes"].(float64); ok && v > 0 {
				tail = int(v)
			}
			out, running, exitInfo, err := ctx.Background.Output(jobID, tail)
			if err != nil {
				return "", err
			}
			status := "running"
			if !running {
				status = exitInfo
			}
			return fmt.Sprintf("job %s [%s]\n%s", jobID, status, out), nil
		},
	}
}

func bashKillTool() ToolDef {
	return ToolDef{
		Spec: provider.ToolSpec{
			Name:        "bash_kill",
			Description: "Stop a background job started with bash_background.",
			Properties: map[string]provider.ToolProp{
				"job_id": {Type: "string", Description: "Job id to kill"},
			},
			Required: []string{"job_id"},
		},
		Execute: func(input map[string]any, ctx *ToolContext) (string, error) {
			jobID, _ := input["job_id"].(string)
			if jobID == "" {
				return "", fmt.Errorf("job_id is required")
			}
			if ctx == nil || ctx.Background == nil {
				return "", fmt.Errorf("background jobs not available")
			}
			if err := ctx.Background.Kill(jobID); err != nil {
				return "", err
			}
			return "killed job " + jobID, nil
		},
	}
}

func bashListTool() ToolDef {
	return ToolDef{
		Spec: provider.ToolSpec{
			Name:        "bash_list",
			Description: "List background shell jobs for this session.",
			Properties:  map[string]provider.ToolProp{},
		},
		Execute: func(input map[string]any, ctx *ToolContext) (string, error) {
			if ctx == nil || ctx.Background == nil {
				return "", fmt.Errorf("background jobs not available")
			}
			lines := ctx.Background.List()
			if len(lines) == 0 {
				return "No background jobs.", nil
			}
			return strings.Join(lines, "\n"), nil
		},
	}
}
