// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package machine

import (
	"math"

	"github.com/shirou/gopsutil/v4/cpu"
)

// busyPercent is the share of processor time spent working between two
// readings of the same processor: everything but idle and I/O wait.
func busyPercent(prev, cur cpu.TimesStat) float64 {
	total := cpuSeconds(cur) - cpuSeconds(prev)
	if total <= 0 {
		return 0
	}
	idle := (cur.Idle + cur.Iowait) - (prev.Idle + prev.Iowait)
	return clampPercent((total - idle) / total * 100)
}

// cpuSeconds is all the time a processor has accounted for. Guest time is
// already included in user time on Linux, so it is not added again.
func cpuSeconds(t cpu.TimesStat) float64 {
	return t.User + t.System + t.Idle + t.Nice + t.Iowait + t.Irq + t.Softirq + t.Steal
}

// coreBusy pairs per-processor readings by position. A processor that went
// away or appeared between readings reads 0.
func coreBusy(prev, cur []cpu.TimesStat) []float64 {
	out := make([]float64, len(cur))
	for i := range cur {
		if i < len(prev) {
			out[i] = busyPercent(prev[i], cur[i])
		}
	}
	return out
}

// perSecond is the rate of a counter between two readings. A counter that
// went backwards (an interface reset) reads 0.
func perSecond(prev, cur uint64, seconds float64) float64 {
	if seconds <= 0 || cur < prev {
		return 0
	}
	return float64(cur-prev) / seconds
}

// processPercent is a process's processor use between two readings, as top
// shows it: 100 is one processor fully busy, so a busy multi-threaded
// process can read above 100.
func processPercent(prevSeconds, curSeconds, wallSeconds float64) float64 {
	if wallSeconds <= 0 || curSeconds < prevSeconds {
		return 0
	}
	return round1((curSeconds - prevSeconds) / wallSeconds * 100)
}

func clampPercent(p float64) float64 {
	return round1(math.Max(0, math.Min(100, p)))
}

func round1(f float64) float64 { return math.Round(f*10) / 10 }
