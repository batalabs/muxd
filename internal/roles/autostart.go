// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package roles

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"time"

	"github.com/batalabs/muxd/internal/config"
	"github.com/batalabs/muxd/internal/daemon"
	"github.com/batalabs/muxd/internal/hub"
	"github.com/charmbracelet/x/term"
)

// EnsureLocal starts the local Hub or hands off to its dashboard for initial model setup.
func EnsureLocal(target string) (bool, error) {
	waitForModel := config.LoadPreferences().Model == ""
	requestedPort := ""
	if target != localhostHub {
		u, err := url.Parse(target)
		if err != nil {
			return false, err
		}
		requestedPort = u.Port()
	}
	check := func() (bool, error) {
		ready, err := checkLocalHubPort(requestedPort)
		if err != nil {
			return false, err
		}
		if waitForModel {
			return ready, nil
		}
		return (requestedPort == "" || ready) && localDaemonReady(), nil
	}
	if !term.IsTerminal(os.Stdin.Fd()) {
		ready, err := check()
		if err != nil {
			return false, err
		}
		if !ready || waitForModel {
			return false, errors.New("no local worker is ready; use muxd start and configure its model in the dashboard")
		}
		return true, nil
	}
	if ready, err := check(); err != nil || ready {
		return finishLocalStart(waitForModel, err)
	}
	var child *exec.Cmd
	var finished chan error
	if ready, err := checkLocalHubPort(""); err != nil {
		return false, err
	} else if !ready {
		if child, finished, err = spawnLocal(); err != nil {
			return false, err
		}
	}
	timeout := time.NewTimer(15 * time.Second)
	defer timeout.Stop()
	retry := time.NewTicker(250 * time.Millisecond)
	defer retry.Stop()
	var childErr error
	for {
		select {
		case <-retry.C:
			if ready, err := check(); err != nil || ready {
				return finishLocalStart(waitForModel, err)
			}
		case err := <-finished:
			// A concurrent client may have started the instance first.
			childErr = err
			finished = nil
		case <-timeout.C:
			if child != nil && finished != nil {
				_ = child.Process.Kill()
			}
			return false, errors.Join(errors.New("local muxd did not start; run muxd start for diagnostics"), childErr)
		}
	}
}

// spawnLocal starts `muxd start` in the background with a hidden console.
// The returned channel reports when that process exits.
func spawnLocal() (*exec.Cmd, chan error, error) {
	executable, err := os.Executable()
	if err != nil {
		return nil, nil, fmt.Errorf("finding the muxd executable: %w", err)
	}
	child := exec.Command(executable, "start")
	detachLocal(child)
	if err := child.Start(); err != nil {
		return nil, nil, fmt.Errorf("starting local muxd: %w", err)
	}
	finished := make(chan error, 1)
	go func() { finished <- child.Wait() }()
	return child, finished, nil
}

// startLocalHub starts the built-in Hub in the background and waits until it
// is accepting requests.
func startLocalHub(timeout time.Duration) error {
	child, finished, err := spawnLocal()
	if err != nil {
		return err
	}
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	retry := time.NewTicker(250 * time.Millisecond)
	defer retry.Stop()
	for {
		select {
		case <-retry.C:
			if ready, err := checkLocalHubPort(""); err != nil || ready {
				return err
			}
		case err := <-finished:
			// Another muxd may have started the Hub first.
			if ready, _ := checkLocalHubPort(""); ready {
				return nil
			}
			return errors.Join(errors.New("local muxd stopped before it was ready; run muxd start for diagnostics"), err)
		case <-deadline.C:
			_ = child.Process.Kill()
			return errors.New("local muxd did not start; run muxd start for diagnostics")
		}
	}
}

func finishLocalStart(setupModel bool, err error) (bool, error) {
	if err != nil {
		return false, err
	}
	if !setupModel {
		return true, nil
	}
	fmt.Println("muxd needs a model before it can start.")
	if err := OpenDashboard(); err != nil {
		fmt.Printf("Could not open the dashboard (%v). Run muxd dashboard in another window.\n", err)
	} else {
		fmt.Println("The muxd dashboard is open in your browser. Add a model on the Models page.")
	}
	fmt.Println("Waiting for the model... (Ctrl+C to stop waiting; the dashboard keeps running)")
	hubAlive := func() bool { ready, err := checkLocalHubPort(""); return err == nil && ready }
	if err := waitForWorker(localDaemonReady, hubAlive, 500*time.Millisecond); err != nil {
		return false, err
	}
	fmt.Println("Model saved. Starting muxd.")
	return true, nil
}

// waitForWorker blocks until the built-in worker starts after model setup,
// or reports an error if the local Hub exits first.
func waitForWorker(workerReady, hubAlive func() bool, interval time.Duration) error {
	for {
		if workerReady() {
			return nil
		}
		if !hubAlive() {
			return errors.New("the local Hub stopped before a model was saved; run muxd again")
		}
		time.Sleep(interval)
	}
}

func checkLocalHubPort(requested string) (bool, error) {
	lock, err := hub.ReadHubLockfile()
	if err != nil || lock.PID <= 0 || !daemon.IsProcessAlive(lock.PID) {
		return false, nil
	}
	if !isBuiltInHub(lock) {
		return false, errors.New("a standalone Hub is already running for this profile; select its HTTPS address with muxd setup or stop it before starting the built-in Hub")
	}
	if requested != "" && requested != strconv.Itoa(lock.Port) {
		return false, fmt.Errorf("your local Hub is on port %d; run muxd setup localhost to discover it automatically", lock.Port)
	}
	return true, nil
}

func isBuiltInHub(lock *hub.HubLockfile) bool {
	if lock.BindAddr != "127.0.0.1" || lock.Token == "" || lock.Port < 1 || lock.Port > 65535 {
		return false
	}
	if lock.Local {
		return true
	}
	// Older combined builds had no marker but used one process for both roles.
	worker, err := daemon.ReadLockfile()
	return err == nil && worker.PID == lock.PID
}
func localDaemonReady() bool {
	lock, err := daemon.ReadLockfile()
	return err == nil && !daemon.IsLockfileStale(lock)
}
