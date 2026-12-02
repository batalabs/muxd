// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package machine

import (
	"context"
	"encoding/csv"
	"errors"
	"io"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// gpuQueryTimeout bounds one nvidia-smi run; a wedged driver must not hold
// up the reading.
const gpuQueryTimeout = 2 * time.Second

var nvidiaSMIArgs = []string{
	"--query-gpu=name,utilization.gpu,memory.used,memory.total,temperature.gpu,power.draw",
	"--format=csv,noheader,nounits",
}

// errNoGPUTool means nvidia-smi is not installed: the machine has no NVIDIA
// GPU section.
var errNoGPUTool = errors.New("nvidia-smi not found")

// GPUQuery runs the GPU query and returns its CSV output.
type GPUQuery func(ctx context.Context) ([]byte, error)

// runNvidiaSMI runs nvidia-smi from PATH, when it is there. The caller
// bounds ctx by gpuQueryTimeout.
func runNvidiaSMI(ctx context.Context) ([]byte, error) {
	path, err := exec.LookPath("nvidia-smi")
	if err != nil {
		return nil, errNoGPUTool
	}
	cmd := exec.CommandContext(ctx, path, nvidiaSMIArgs...)
	cmd.WaitDelay = 500 * time.Millisecond
	return cmd.Output()
}

// parseNvidiaSMI reads nvidia-smi's CSV output, one GPU per line. Values it
// cannot report ("[N/A]", "[Not Supported]") are nil.
func parseNvidiaSMI(out []byte) []GPU {
	r := csv.NewReader(strings.NewReader(string(out)))
	r.FieldsPerRecord = -1
	r.TrimLeadingSpace = true
	var gpus []GPU
	for {
		rec, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil || len(rec) < 6 || strings.TrimSpace(rec[0]) == "" {
			continue
		}
		gpus = append(gpus, GPU{
			Name:        strings.TrimSpace(rec[0]),
			Utilization: csvNumber(rec[1]),
			MemoryUsed:  csvNumber(rec[2]),
			MemoryTotal: csvNumber(rec[3]),
			Temperature: csvNumber(rec[4]),
			PowerDraw:   csvNumber(rec[5]),
		})
	}
	return gpus
}

func csvNumber(s string) *float64 {
	f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil {
		return nil
	}
	return &f
}
