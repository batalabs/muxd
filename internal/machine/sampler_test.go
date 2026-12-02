// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package machine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shirou/gopsutil/v4/cpu"
)

func TestBusyPercent(t *testing.T) {
	tests := []struct {
		name      string
		prev, cur cpu.TimesStat
		want      float64
	}{
		{name: "half busy", prev: cpu.TimesStat{User: 10, Idle: 10}, cur: cpu.TimesStat{User: 15, Idle: 15}, want: 50},
		{name: "I/O wait counts as idle", prev: cpu.TimesStat{}, cur: cpu.TimesStat{System: 1, Idle: 2, Iowait: 1}, want: 25},
		{name: "all busy", prev: cpu.TimesStat{User: 1}, cur: cpu.TimesStat{User: 2, Irq: 1}, want: 100},
		{name: "no time passed", prev: cpu.TimesStat{User: 5}, cur: cpu.TimesStat{User: 5}, want: 0},
		{name: "counters went backwards", prev: cpu.TimesStat{User: 9, Idle: 9}, cur: cpu.TimesStat{User: 1, Idle: 1}, want: 0},
		{name: "rounds to one decimal", prev: cpu.TimesStat{}, cur: cpu.TimesStat{User: 1, Idle: 2}, want: 33.3},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := busyPercent(tc.prev, tc.cur); got != tc.want {
				t.Fatalf("busyPercent = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestCoreBusy(t *testing.T) {
	prev := []cpu.TimesStat{{User: 0, Idle: 0}}
	cur := []cpu.TimesStat{{User: 3, Idle: 1}, {User: 5, Idle: 5}}
	got := coreBusy(prev, cur)
	if len(got) != 2 || got[0] != 75 || got[1] != 0 {
		t.Fatalf("coreBusy = %v, want [75 0] (a new core reads 0)", got)
	}
}

func TestRates(t *testing.T) {
	tests := []struct {
		name                 string
		seconds, wantRate    float64
		procPrev, procCur    float64
		wantProc             float64
		counterPrev, counter uint64
	}{
		{name: "steady traffic and one busy core", counterPrev: 1000, counter: 4000, seconds: 3, wantRate: 1000, procPrev: 1, procCur: 4, wantProc: 100},
		{name: "counter reset", counterPrev: 5000, counter: 10, seconds: 3, wantRate: 0, procPrev: 4, procCur: 1, wantProc: 0},
		{name: "two threads busy", counterPrev: 0, counter: 0, seconds: 2, wantRate: 0, procPrev: 0, procCur: 4, wantProc: 200},
		{name: "no time", counterPrev: 0, counter: 10, seconds: 0, wantRate: 0, procPrev: 0, procCur: 1, wantProc: 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := perSecond(tc.counterPrev, tc.counter, tc.seconds); got != tc.wantRate {
				t.Errorf("perSecond = %v, want %v", got, tc.wantRate)
			}
			if got := processPercent(tc.procPrev, tc.procCur, tc.seconds); got != tc.wantProc {
				t.Errorf("processPercent = %v, want %v", got, tc.wantProc)
			}
		})
	}
}

func TestBusiest(t *testing.T) {
	prev := map[int32]float64{1: 0, 2: 0, 3: 0, 4: 10}
	cur := map[int32]float64{1: 1, 2: 3, 3: 3, 4: 10, 5: 99} // 5 started since the last reading
	got := busiest(prev, cur, 1, 3)
	want := []pidUse{{pid: 2, cpu: 300}, {pid: 3, cpu: 300}, {pid: 1, cpu: 100}}
	if len(got) != len(want) {
		t.Fatalf("busiest = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("busiest = %v, want %v", got, want)
		}
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestReadDrives(t *testing.T) {
	root := t.TempDir()
	block := filepath.Join(root, "sys", "block")
	// NVMe: the controller has its hwmon sensor directly.
	writeFile(t, filepath.Join(block, "nvme0n1", "size"), "1953525168\n")
	writeFile(t, filepath.Join(block, "nvme0n1", "device", "model"), "Samsung SSD 990 PRO 1TB                 \n")
	writeFile(t, filepath.Join(block, "nvme0n1", "device", "hwmon3", "temp1_input"), "41850\n")
	// SATA with drivetemp.
	writeFile(t, filepath.Join(block, "sda", "size"), "7814037168\n")
	writeFile(t, filepath.Join(block, "sda", "device", "model"), "WDC WD40EFRX-68N\n")
	writeFile(t, filepath.Join(block, "sda", "device", "hwmon", "hwmon1", "temp1_input"), "35000\n")
	// A drive whose temperature is not readable.
	writeFile(t, filepath.Join(block, "sdb", "size"), "62521344\n")
	writeFile(t, filepath.Join(block, "sdb", "device", "model"), "USB Flash\n")
	// Virtual devices and an empty card reader are left out.
	writeFile(t, filepath.Join(block, "loop0", "size"), "100\n")
	writeFile(t, filepath.Join(block, "loop0", "device", "model"), "loop\n")
	writeFile(t, filepath.Join(block, "dm-0", "size"), "100\n")
	writeFile(t, filepath.Join(block, "zram0", "size"), "100\n")
	writeFile(t, filepath.Join(block, "sdc", "size"), "0\n")
	writeFile(t, filepath.Join(block, "sdc", "device", "model"), "Card Reader\n")

	got := readDrives(root)
	type row struct {
		name, model string
		size        uint64
		temp        string
	}
	var rows []row
	for _, d := range got {
		temp := "nil"
		if d.Temperature != nil {
			temp = fmt.Sprint(*d.Temperature)
		}
		rows = append(rows, row{d.Name, d.Model, d.Size, temp})
	}
	want := []row{
		{"nvme0n1", "Samsung SSD 990 PRO 1TB", 1953525168 * 512, "41.9"},
		{"sda", "WDC WD40EFRX-68N", 7814037168 * 512, "35"},
		{"sdb", "USB Flash", 62521344 * 512, "nil"},
	}
	if len(rows) != len(want) {
		t.Fatalf("drives = %+v, want %+v", rows, want)
	}
	for i := range want {
		if rows[i] != want[i] {
			t.Errorf("drive %d = %+v, want %+v", i, rows[i], want[i])
		}
	}
	if got := readDrives(filepath.Join(root, "missing")); got != nil {
		t.Errorf("readDrives without sysfs = %+v, want nil", got)
	}
}

// TestSamplerReadsThisMachine takes real readings: it checks the shape and
// the caching, not the values, which depend on the machine.
func TestSamplerReadsThisMachine(t *testing.T) {
	var gpuCalls atomic.Int32
	s := &Sampler{
		SysRoot:     t.TempDir(),
		MinInterval: time.Hour,
		GPU: func(ctx context.Context) ([]byte, error) {
			gpuCalls.Add(1)
			if _, ok := ctx.Deadline(); !ok {
				return nil, errors.New("GPU query without a deadline")
			}
			return []byte("Fixture GPU, 12, 100, 200, 50, 75.5\n"), nil
		},
	}
	first := s.Sample(context.Background())
	if first.Machine.Hostname == "" || first.Machine.Threads == 0 || first.Machine.OS == "" {
		t.Errorf("machine facts missing: %+v", first.Machine)
	}
	if first.Memory.Total == 0 {
		t.Error("memory total is 0")
	}
	if first.Processes.Total == 0 {
		t.Error("no processes counted")
	}
	if len(first.Processes.Top) > topProcesses {
		t.Errorf("%d top processes, want at most %d", len(first.Processes.Top), topProcesses)
	}
	if len(first.GPUs) != 1 || first.GPUs[0].Name != "Fixture GPU" {
		t.Errorf("GPUs = %+v, want the fixture GPU", first.GPUs)
	}
	if first.CPU.Total < 0 || first.CPU.Total > 100 {
		t.Errorf("CPU total %v out of range", first.CPU.Total)
	}
	second := s.Sample(context.Background())
	if !second.CollectedAt.Equal(first.CollectedAt) || gpuCalls.Load() != 1 {
		t.Errorf("a second request within MinInterval read the machine again (GPU queries: %d)", gpuCalls.Load())
	}
}

func TestSamplerWithoutGPU(t *testing.T) {
	s := &Sampler{SysRoot: t.TempDir(), GPU: func(context.Context) ([]byte, error) { return nil, errNoGPUTool }}
	if got := s.Sample(context.Background()).GPUs; got != nil {
		t.Fatalf("GPUs = %+v, want none when nvidia-smi is absent", got)
	}
}
