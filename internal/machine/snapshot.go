// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

// Package machine describes the computer a worker runs on: what it is (host,
// operating system, processor) and how busy it is right now (processor,
// memory, disks, network, GPUs, drives and the busiest processes).
//
// Process entries carry a name only, never a command line or arguments,
// because those often hold paths, tokens and other private details.
package machine

import "time"

// Snapshot is one reading of the machine. Sections the platform cannot
// provide are empty or nil.
type Snapshot struct {
	CollectedAt time.Time  `json:"collected_at"`
	Machine     Facts      `json:"machine"`
	CPU         CPU        `json:"cpu"`
	Memory      Memory     `json:"memory"`
	Swap        Swap       `json:"swap"`
	Disks       []Disk     `json:"disks"`
	Network     *Network   `json:"network"`
	GPUs        []GPU      `json:"gpus"`
	Drives      []Drive    `json:"drives"`
	Processes   Processes  `json:"processes"`
	Load        *LoadAvg   `json:"load"`
	Uptime      uint64     `json:"uptime_seconds"`
	BootTime    *time.Time `json:"boot_time,omitempty"`
}

// Facts is what the machine is. Everything but the addresses is read once.
type Facts struct {
	Hostname  string   `json:"hostname"`
	OS        string   `json:"os"`
	Kernel    string   `json:"kernel"`
	Arch      string   `json:"arch"`
	CPUModel  string   `json:"cpu_model"`
	Cores     int      `json:"cores"`
	Threads   int      `json:"threads"`
	Addresses []string `json:"addresses"`
}

// CPU is processor use in percent since the previous reading.
type CPU struct {
	Total float64   `json:"total"`
	Cores []float64 `json:"cores"`
}

// Memory is physical memory in bytes.
type Memory struct {
	Total     uint64 `json:"total"`
	Used      uint64 `json:"used"`
	Available uint64 `json:"available"`
}

// Swap is swap space (the page file on Windows) in bytes.
type Swap struct {
	Total uint64 `json:"total"`
	Used  uint64 `json:"used"`
}

// Disk is one mounted filesystem backed by real storage.
type Disk struct {
	Mount  string `json:"mount"`
	Device string `json:"device"`
	FSType string `json:"fstype"`
	Total  uint64 `json:"total"`
	Used   uint64 `json:"used"`
	Free   uint64 `json:"free"`
}

// Network is traffic in bytes per second on all non-loopback interfaces.
type Network struct {
	RxPerSec float64 `json:"rx_bytes_per_sec"`
	TxPerSec float64 `json:"tx_bytes_per_sec"`
}

// GPU is one NVIDIA GPU as nvidia-smi reports it. A nil field was not
// reported ("[N/A]").
type GPU struct {
	Name        string   `json:"name"`
	Utilization *float64 `json:"utilization"`
	MemoryUsed  *float64 `json:"memory_used_mib"`
	MemoryTotal *float64 `json:"memory_total_mib"`
	Temperature *float64 `json:"temperature_c"`
	PowerDraw   *float64 `json:"power_watts"`
}

// Drive is a physical drive. Temperature is nil when it is not readable
// without root.
type Drive struct {
	Name        string   `json:"name"`
	Model       string   `json:"model"`
	Size        uint64   `json:"size_bytes"`
	Temperature *float64 `json:"temperature_c"`
}

// Processes is the process count and the busiest few by processor use.
type Processes struct {
	Total int       `json:"total"`
	Top   []Process `json:"top"`
}

// Process is one running program: its name only, never its arguments.
type Process struct {
	PID    int32   `json:"pid"`
	Name   string  `json:"name"`
	CPU    float64 `json:"cpu"`
	Memory uint64  `json:"memory_bytes"`
}

// LoadAvg is the run-queue load average, where the platform has one.
type LoadAvg struct {
	One     float64 `json:"one"`
	Five    float64 `json:"five"`
	Fifteen float64 `json:"fifteen"`
}
