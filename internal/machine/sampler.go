// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package machine

import (
	"context"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/load"
	"github.com/shirou/gopsutil/v4/mem"
	"github.com/shirou/gopsutil/v4/net"
)

const (
	// defaultMinInterval is how often the sampler really reads the machine.
	// Requests in between get the last snapshot, so any number of open pages
	// costs one reading per interval.
	defaultMinInterval = time.Second
	// primeDelay is the gap between the two readings the first request
	// takes, so its processor and network figures are not empty.
	primeDelay = 300 * time.Millisecond
)

// Sampler reads snapshots of this machine. It keeps the previous counters,
// so processor, network and process figures are averages since the last
// reading rather than the result of a long sleep. The zero value is ready
// to use and safe for concurrent use.
type Sampler struct {
	// GPU runs the GPU query. Nil runs nvidia-smi from PATH.
	GPU GPUQuery
	// SysRoot is where /sys and /etc are found. Empty means "/".
	SysRoot string
	// MinInterval is the shortest time between real readings. Zero means
	// one second.
	MinInterval time.Duration

	mu       sync.Mutex
	facts    *Facts
	boot     uint64
	prev     *counters
	last     Snapshot
	lastRead time.Time
}

// counters are the cumulative figures that only mean something as a
// difference between two readings.
type counters struct {
	at       time.Time
	total    cpu.TimesStat
	cores    []cpu.TimesStat
	rx, tx   uint64
	hasNet   bool
	procs    map[int32]float64
	numProcs int
}

// Sample returns a snapshot of the machine, read now unless the last one is
// younger than MinInterval.
func (s *Sampler) Sample(ctx context.Context) Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	if !s.lastRead.IsZero() && now.Sub(s.lastRead) < s.minInterval() {
		return s.last
	}
	if s.facts == nil {
		f, boot := readFacts(ctx, s.root())
		s.facts, s.boot = &f, boot
	}
	cur := readCounters(ctx)
	if s.prev == nil {
		s.prev = cur
		select {
		case <-time.After(primeDelay):
		case <-ctx.Done():
		}
		cur = readCounters(ctx)
	}
	snap := s.read(ctx, s.prev, cur)
	s.prev, s.last, s.lastRead = cur, snap, time.Now()
	return snap
}

func (s *Sampler) minInterval() time.Duration {
	if s.MinInterval > 0 {
		return s.MinInterval
	}
	return defaultMinInterval
}

func (s *Sampler) root() string {
	if s.SysRoot != "" {
		return s.SysRoot
	}
	return "/"
}

func readCounters(ctx context.Context) *counters {
	c := &counters{at: time.Now()}
	if t, err := cpu.TimesWithContext(ctx, false); err == nil && len(t) > 0 {
		c.total = t[0]
	}
	if t, err := cpu.TimesWithContext(ctx, true); err == nil {
		c.cores = t
	}
	if nics, err := net.IOCountersWithContext(ctx, true); err == nil {
		c.hasNet = true
		for _, n := range nics {
			if loopbackInterface(n.Name) {
				continue
			}
			c.rx += n.BytesRecv
			c.tx += n.BytesSent
		}
	}
	c.procs, c.numProcs = processTimes(ctx)
	return c
}

func loopbackInterface(name string) bool {
	lower := strings.ToLower(name)
	return lower == "lo" || lower == "lo0" || strings.Contains(lower, "loopback")
}

// read builds a snapshot from two counter readings and the current state.
func (s *Sampler) read(ctx context.Context, prev, cur *counters) Snapshot {
	wall := cur.at.Sub(prev.at).Seconds()
	snap := Snapshot{
		CollectedAt: cur.at.UTC(),
		Machine:     *s.facts,
		CPU:         CPU{Total: busyPercent(prev.total, cur.total), Cores: coreBusy(prev.cores, cur.cores)},
		Disks:       readDisks(ctx),
		Processes:   Processes{Total: cur.numProcs, Top: describeProcesses(ctx, busiest(prev.procs, cur.procs, wall, topProcesses))},
	}
	snap.Machine.Addresses = interfaceAddresses()
	if prev.hasNet && cur.hasNet {
		snap.Network = &Network{RxPerSec: perSecond(prev.rx, cur.rx, wall), TxPerSec: perSecond(prev.tx, cur.tx, wall)}
	}
	if v, err := mem.VirtualMemoryWithContext(ctx); err == nil {
		snap.Memory = Memory{Total: v.Total, Used: v.Used, Available: v.Available}
	}
	if sw, err := mem.SwapMemoryWithContext(ctx); err == nil {
		snap.Swap = Swap{Total: sw.Total, Used: sw.Used}
	}
	// Windows has no load average; gopsutil emulates one with a background
	// goroutine that would outlive the request, so it is not asked.
	if runtime.GOOS != "windows" {
		if l, err := load.AvgWithContext(ctx); err == nil {
			snap.Load = &LoadAvg{One: l.Load1, Five: l.Load5, Fifteen: l.Load15}
		}
	}
	if s.boot > 0 {
		boot := time.Unix(int64(s.boot), 0).UTC()
		snap.BootTime = &boot
		if up := cur.at.Sub(boot); up > 0 {
			snap.Uptime = uint64(up.Seconds())
		}
	}
	snap.GPUs = s.readGPUs(ctx)
	if runtime.GOOS == "linux" || s.SysRoot != "" {
		snap.Drives = readDrives(s.root())
	}
	return snap
}

func (s *Sampler) readGPUs(ctx context.Context) []GPU {
	query := s.GPU
	if query == nil {
		query = runNvidiaSMI
	}
	ctx, cancel := context.WithTimeout(ctx, gpuQueryTimeout)
	defer cancel()
	out, err := query(ctx)
	if err != nil {
		return nil
	}
	return parseNvidiaSMI(out)
}
