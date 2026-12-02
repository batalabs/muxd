// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"sync"

	"github.com/batalabs/muxd/internal/store"
)

// agentBusy marks agents "working" while the channel router handles their
// messages and puts back the status they had before, so an "active" agent
// stays counted as active after its first message. Messages for one agent
// can overlap; the status is restored when the last one finishes. The zero
// value is ready to use.
type agentBusy struct {
	mu   sync.Mutex
	runs map[string]*agentRun
}

type agentRun struct {
	running int
	before  string
}

// begin marks agent id as working and returns the function that ends this
// message. current is the status read from the store before handling.
func (b *agentBusy) begin(st *store.Store, id, current string) (end func()) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.runs == nil {
		b.runs = make(map[string]*agentRun)
	}
	run := b.runs[id]
	if run == nil {
		if current == "working" {
			current = "idle" // left behind by a Hub that stopped mid-message
		}
		run = &agentRun{before: current}
		b.runs[id] = run
		_ = st.UpdateWorkerStatus(id, "working")
	}
	run.running++
	return func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		if run.running--; run.running == 0 {
			delete(b.runs, id)
			_ = st.UpdateWorkerStatus(id, run.before)
		}
	}
}
