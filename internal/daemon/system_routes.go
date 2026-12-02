// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package daemon

import (
	"maps"
	"net/http"
	"sort"

	"github.com/batalabs/muxd/internal/agent"
	"github.com/batalabs/muxd/internal/machine"
)

// systemReport is GET /api/system: a snapshot of this machine and the
// sessions with a turn in progress.
type systemReport struct {
	machine.Snapshot
	RunningSessions []string `json:"running_sessions"`
}

// handleSystem reports this machine for the Hub's worker page.
//
// Unlike /api/config it accepts a shared Hub's credential: that credential
// already runs agent turns, with their shell and file tools, on this
// machine, so the figures here reveal nothing it could not read itself.
// Processes are listed by name only, never with their arguments.
func (s *Server) handleSystem(w http.ResponseWriter, r *http.Request) {
	report := systemReport{Snapshot: s.machine.Sample(r.Context()), RunningSessions: s.runningSessions()}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, report)
}

// runningSessions lists the sessions whose agent is in a turn.
func (s *Server) runningSessions() []string {
	s.mu.Lock()
	agents := make(map[string]*agent.Service, len(s.agents))
	maps.Copy(agents, s.agents)
	s.mu.Unlock()
	// IsRunning takes the agent's own lock; never hold s.mu around it.
	ids := []string{}
	for id, ag := range agents {
		if ag != nil && ag.IsRunning() {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids
}
