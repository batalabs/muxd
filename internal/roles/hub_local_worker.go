// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package roles

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/batalabs/muxd/internal/hub"
)

// startSameMachineWorker runs a worker inside the shared Hub's process. The
// Hub enrolls it with its own credential and reaches it over loopback, so its
// traffic never leaves this computer. A worker that fails or is revoked stops
// on its own; the Hub keeps serving. It returns a function that stops the
// worker and waits for it (nil when it did not start), and a line for the
// Hub's startup summary.
func startSameMachineWorker(ctx context.Context, version string, h *hub.Hub, cfg hub.NetworkConfig) (func() error, string) {
	if cfg.LocalWorkerWorkspace == "" {
		return nil, fmt.Sprintf("not started: %v", errNoLocalWorkerWorkspace)
	}
	name, _ := os.Hostname()
	if name == "" {
		name = "Hub computer"
	}
	if len(name) > 120 {
		name = name[:120]
	}
	enrollment, err := h.EnableLocalWorker(ctx, name)
	if err != nil {
		return nil, fmt.Sprintf("not started: %v", err)
	}
	paired := &workerEnrollment{Origin: enrollment.URL, ID: enrollment.ID, Credential: enrollment.Credential, workspace: cfg.LocalWorkerWorkspace, quiet: true}
	workerCtx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() {
		err := runWorker(workerCtx, version, nil, paired)
		if err != nil && workerCtx.Err() == nil {
			if errors.Is(err, hub.ErrWorkerAccess) {
				err = errors.New("its access was revoked in Worker access; it returns at the next Hub start")
			}
			fmt.Fprintln(os.Stderr, "worker on this machine stopped:", err)
		}
		done <- err
	}()
	return func() error {
		cancel()
		<-done
		return nil
	}, fmt.Sprintf("%s, project %s", name, cfg.LocalWorkerWorkspace)
}
