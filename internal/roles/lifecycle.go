// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package roles

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/batalabs/muxd/internal/config"
	"github.com/batalabs/muxd/internal/daemon"
	"github.com/batalabs/muxd/internal/hub"
)

type localHub struct {
	url        string
	credential string
	// setModelReloader lets the worker register how it applies a model saved
	// on the Hub's Models page.
	setModelReloader func(func(config.Preferences) error)
}

// RunLocal starts a loopback-only Hub and the worker for the current project.
func RunLocal(version string) error {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	return runLocal(ctx, version)
}

func runLocal(ctx context.Context, version string) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	ready := make(chan localHub, 1)
	hubDone := make(chan error, 1)
	go func() { hubDone <- runHub(ctx, version, ready, cancel) }()

	var local localHub
	select {
	case local = <-ready:
	case err := <-hubDone:
		return err
	case <-ctx.Done():
		return <-hubDone
	}

	if config.LoadPreferences().Model == "" {
		fmt.Fprintln(os.Stderr, "Waiting for a model. Run muxd dashboard to configure one in the local Hub.")
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()
		for config.LoadPreferences().Model == "" {
			select {
			case <-ticker.C:
			case err := <-hubDone:
				return err
			case <-ctx.Done():
				return <-hubDone
			}
		}
	}

	workerDone := make(chan error, 1)
	go func() { workerDone <- runWorker(ctx, version, &local, nil) }()
	select {
	case err := <-workerDone:
		cancel()
		return errors.Join(err, <-hubDone)
	case err := <-hubDone:
		cancel()
		return errors.Join(err, <-workerDone)
	case <-ctx.Done():
		return errors.Join(<-workerDone, <-hubDone)
	}
}

func serveRole(ctx context.Context, ready <-chan struct{}, serve func() error, shutdown func(context.Context) error, started func()) error {
	if ctx.Err() != nil {
		return nil
	}
	done := make(chan error, 1)
	go func() { done <- serve() }()
	select {
	case <-ready:
	case err := <-done:
		return err
	}
	if started != nil {
		started()
	}
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		deadline, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return errors.Join(shutdown(deadline), <-done)
	}
}

func lockRole(role string) (func(), error) {
	dir, err := config.DataDir()
	if err != nil {
		return nil, fmt.Errorf("finding data directory: %w", err)
	}
	file, err := os.OpenFile(filepath.Join(dir, role+".owner"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, fmt.Errorf("opening %s ownership lock: %w", role, err)
	}
	if err := tryLock(file); err != nil {
		_ = file.Close()
		return nil, profileConflict(role)
	}
	// Older executables do not claim the ownership lock. Protect the live instance
	// described by their discovery file before starting against the same database.
	switch role {
	case "daemon":
		if lf, err := daemon.ReadLockfile(); err == nil && !daemon.IsLockfileStale(lf) {
			_ = file.Close()
			return nil, profileConflict(role)
		}
	case "hub":
		if lf, err := hub.ReadHubLockfile(); err == nil && daemon.IsProcessAlive(lf.PID) {
			_ = file.Close()
			return nil, profileConflict(role)
		}
	}
	return func() { _ = file.Close() }, nil
}

var (
	errStandaloneHub = errors.New("a standalone Hub (muxd hub) is already running for this profile; " +
		"open its address in a browser, or stop it: Ctrl+C in its window, or muxd hub service uninstall if it runs as a service")
	errNoLocalHub = errors.New("no built-in Hub is running for this profile; run muxd to start it")
)

// runningHub returns the live Hub described by this profile's discovery file.
func runningHub() (lock *hub.HubLockfile, builtIn bool) {
	lock, err := hub.ReadHubLockfile()
	if err != nil || lock.PID <= 0 || !daemon.IsProcessAlive(lock.PID) {
		return nil, false
	}
	return lock, isBuiltInHub(lock)
}

// profileConflict explains which muxd process already owns a role in this profile.
func profileConflict(role string) error {
	if lock, builtIn := runningHub(); lock != nil {
		if !builtIn {
			return errStandaloneHub
		}
		return errors.New("muxd is already running for this profile; run muxd stop to stop it")
	}
	if role == "daemon" {
		return errors.New("a muxd worker is already running for this profile; stop it before starting another")
	}
	return errors.New("a muxd Hub is already running for this profile; stop it before starting another")
}
