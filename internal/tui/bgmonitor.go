// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/batalabs/muxd/internal/daemon"
)

const bgPollInterval = 1 * time.Second
const bgSpinInterval = 120 * time.Millisecond

var bgSpinFrames = []string{"-", "\\", "|", "/"}

// BackgroundJobsMsg delivers running background shell jobs from the daemon.
type BackgroundJobsMsg struct {
	Jobs []daemon.BackgroundJobStatus
	Err  error
}

// bgSpinTickMsg drives background status animation independently from bubble spinner.
type bgSpinTickMsg struct{}

func bgSpinTickCmd() tea.Cmd {
	return tea.Tick(bgSpinInterval, func(time.Time) tea.Msg { return bgSpinTickMsg{} })
}

func pollBackgroundJobsCmd(d *daemon.DaemonClient, sessionID string) tea.Cmd {
	if d == nil || sessionID == "" {
		return nil
	}
	return tea.Tick(bgPollInterval, func(time.Time) tea.Msg {
		st, err := d.GetSessionStatus(sessionID)
		if err != nil {
			return BackgroundJobsMsg{Err: err}
		}
		jobs := []daemon.BackgroundJobStatus{}
		if st != nil && len(st.BackgroundJobs) > 0 {
			jobs = st.BackgroundJobs
		}
		return BackgroundJobsMsg{Jobs: jobs}
	})
}

// resumeBackgroundJobsCmd checks once on session resume (no poll loop if idle).
func resumeBackgroundJobsCmd(d *daemon.DaemonClient, sessionID string) tea.Cmd {
	if d == nil || sessionID == "" {
		return nil
	}
	return func() tea.Msg {
		st, err := d.GetSessionStatus(sessionID)
		if err != nil || st == nil || len(st.BackgroundJobs) == 0 {
			return nil
		}
		return BackgroundJobsMsg{Jobs: st.BackgroundJobs}
	}
}

func parseBgJobStarted(result string) (id, command string) {
	for _, line := range strings.Split(result, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "Started background job ") {
			id = strings.TrimSpace(strings.TrimPrefix(line, "Started background job "))
		}
		if strings.HasPrefix(line, "command: ") {
			command = strings.TrimPrefix(line, "command: ")
		}
	}
	return id, command
}

func (m Model) stopBgMonitor() (Model, tea.Cmd) {
	m.bgRunningJobs = nil
	m.bgPollMisses = 0
	m.bgSpinFrame = 0
	return m, nil
}

func (m Model) buildBackgroundStatus() string {
	if len(m.bgRunningJobs) == 0 {
		return ""
	}
	n := len(m.bgRunningJobs)
	j := m.bgRunningJobs[0]
	cmd := strings.TrimSpace(j.Command)
	if len(cmd) > 48 {
		cmd = cmd[:45] + "..."
	}
	if n == 1 {
		if cmd != "" {
			return fmt.Sprintf("Background: %s (%s)", j.ID, cmd)
		}
		return fmt.Sprintf("Background: %s", j.ID)
	}
	return fmt.Sprintf("Background: %d jobs running (%s …)", n, j.ID)
}

func (m Model) handleBackgroundJobs(msg BackgroundJobsMsg) (tea.Model, tea.Cmd) {
	if len(m.bgRunningJobs) == 0 && len(msg.Jobs) == 0 && msg.Err == nil {
		return m, nil
	}

	if msg.Err != nil {
		if len(m.bgRunningJobs) > 0 {
			return m, pollBackgroundJobsCmd(m.Daemon, m.Session.ID)
		}
		return m, nil
	}

	if len(msg.Jobs) > 0 {
		m.bgRunningJobs = msg.Jobs
		m.bgPollMisses = 0
		return m, tea.Batch(bgSpinTickCmd(), pollBackgroundJobsCmd(m.Daemon, m.Session.ID))
	}

	// Daemon reports no running jobs.
	if len(m.bgRunningJobs) == 0 {
		return m.stopBgMonitor()
	}
	m.bgPollMisses++
	if m.bgPollMisses >= 3 {
		return m.stopBgMonitor()
	}
	return m, pollBackgroundJobsCmd(m.Daemon, m.Session.ID)
}

// watchBackgroundJobs starts monitoring after bash_background succeeds.
func (m Model) watchBackgroundJobs(id, command string) (Model, tea.Cmd) {
	if id == "" || m.Daemon == nil || m.Session == nil {
		return m, nil
	}
	m.bgRunningJobs = []daemon.BackgroundJobStatus{{ID: id, Command: command, Running: true}}
	m.bgPollMisses = 0
	m.bgSpinFrame = 0
	return m, tea.Batch(bgSpinTickCmd(), pollBackgroundJobsCmd(m.Daemon, m.Session.ID))
}
