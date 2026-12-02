// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package machine

import (
	"context"
	"sort"
	"strings"
	"unicode"

	"github.com/shirou/gopsutil/v4/process"
)

// topProcesses is how many of the busiest processes a snapshot lists.
const topProcesses = 10

// maxProcessName bounds a name for display.
const maxProcessName = 64

// processTimes reads each process's total processor seconds. Processes the
// worker may not inspect are left out of the map but still counted.
func processTimes(ctx context.Context) (map[int32]float64, int) {
	pids, err := process.PidsWithContext(ctx)
	if err != nil {
		return nil, 0
	}
	times := make(map[int32]float64, len(pids))
	for _, pid := range pids {
		if ctx.Err() != nil {
			break
		}
		p := &process.Process{Pid: pid}
		t, err := p.TimesWithContext(ctx)
		if err != nil {
			continue
		}
		times[pid] = t.User + t.System
	}
	return times, len(pids)
}

type pidUse struct {
	pid int32
	cpu float64
}

// busiest ranks processes present in both readings by processor use.
func busiest(prev, cur map[int32]float64, wallSeconds float64, n int) []pidUse {
	var ranked []pidUse
	for pid, seconds := range cur {
		before, ok := prev[pid]
		if !ok {
			continue
		}
		ranked = append(ranked, pidUse{pid: pid, cpu: processPercent(before, seconds, wallSeconds)})
	}
	sort.Slice(ranked, func(i, j int) bool {
		if ranked[i].cpu != ranked[j].cpu {
			return ranked[i].cpu > ranked[j].cpu
		}
		return ranked[i].pid < ranked[j].pid
	})
	if len(ranked) > n {
		ranked = ranked[:n]
	}
	return ranked
}

// describeProcesses adds the name and resident memory of each ranked
// process. Only the executable's name is read, never its arguments.
func describeProcesses(ctx context.Context, ranked []pidUse) []Process {
	out := make([]Process, 0, len(ranked))
	for _, r := range ranked {
		p := &process.Process{Pid: r.pid}
		name, err := p.NameWithContext(ctx)
		if err != nil {
			continue // exited since it was measured
		}
		entry := Process{PID: r.pid, Name: processName(name), CPU: r.cpu}
		if mem, err := p.MemoryInfoWithContext(ctx); err == nil && mem != nil {
			entry.Memory = mem.RSS
		}
		out = append(out, entry)
	}
	return out
}

// processName keeps a process name to the base name of its executable,
// without control characters, at a bounded length.
func processName(name string) string {
	name = strings.TrimSpace(name)
	if i := strings.LastIndexAny(name, `/\`); i >= 0 && i < len(name)-1 {
		name = name[i+1:]
	}
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, name)
	if r := []rune(name); len(r) > maxProcessName {
		name = string(r[:maxProcessName])
	}
	return name
}
