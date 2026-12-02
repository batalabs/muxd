// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package daemon

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/batalabs/muxd/internal/config"
)

// LockfileData is the JSON structure stored in the daemon lockfile.
type LockfileData struct {
	PID       int       `json:"pid"`
	Port      int       `json:"port"`
	BindAddr  string    `json:"bind_addr,omitempty"`
	Token     string    `json:"token,omitempty"`
	RunToken  string    `json:"local_run_token,omitempty"`
	StartedAt time.Time `json:"started_at"`
}

// LockfileName is the filename of the daemon lockfile.
const LockfileName = "server.lock"

// ownerLockName is held under an exclusive OS lock for as long as a worker
// runs. The operating system releases it when the process exits, so it is
// never stale, and two workers starting together cannot both claim it.
const ownerLockName = "server.owner"

// errWorkerRunning reports that another worker owns this profile.
var errWorkerRunning = errors.New("a worker is already running for this profile")

// claimWorkerLock takes this profile's worker ownership lock. It returns
// errWorkerRunning while another worker holds it, and a release function
// otherwise.
func claimWorkerLock() (func(), error) {
	dir, err := config.DataDir()
	if err != nil {
		return nil, fmt.Errorf("finding data directory: %w", err)
	}
	file, err := os.OpenFile(filepath.Join(dir, ownerLockName), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("opening worker ownership lock: %w", err)
	}
	if err := tryLockFile(file); err != nil {
		_ = file.Close()
		return nil, errWorkerRunning
	}
	var once sync.Once
	return func() { once.Do(func() { _ = file.Close() }) }, nil
}

// LockfilePath returns the path to the daemon lockfile.
func LockfilePath() (string, error) {
	dir, err := config.DataDir()
	if err != nil {
		return "", fmt.Errorf("lockfile path: %w", err)
	}
	return filepath.Join(dir, LockfileName), nil
}

// WriteLockfile writes the daemon lockfile with the current PID, port, bind address, and timestamp.
func WriteLockfile(port int, token, bindAddr string) error {
	return writeLockfileData(LockfileData{
		PID:       os.Getpid(),
		Port:      port,
		BindAddr:  bindAddr,
		Token:     token,
		StartedAt: time.Now(),
	})
}

func writeLockfileData(data LockfileData) error {
	path, err := LockfilePath()
	if err != nil {
		return err
	}
	content, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return fmt.Errorf("marshaling lockfile: %w", err)
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".server-lock-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, err = file.Write(content)
	closeErr := file.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(file.Name(), path)
}

// ReadLockfile reads and parses the daemon lockfile.
// Returns an error if the file does not exist or cannot be parsed.
func ReadLockfile() (*LockfileData, error) {
	p, err := LockfilePath()
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return nil, fmt.Errorf("reading lockfile: %w", err)
	}
	var lf LockfileData
	if err := json.Unmarshal(b, &lf); err != nil {
		return nil, fmt.Errorf("parsing lockfile: %w", err)
	}
	return &lf, nil
}

// RemoveLockfile removes the daemon lockfile.
func RemoveLockfile() error {
	p, err := LockfilePath()
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("removing lockfile: %w", err)
	}
	return nil
}

// IsLockfileStale checks whether the lockfile refers to a running, healthy daemon.
// Returns true if the lockfile is stale (process dead or not responding).
func IsLockfileStale(lf *LockfileData) bool {
	if !IsProcessAlive(lf.PID) {
		return true
	}
	// PID is alive -- verify with HTTP health check
	host := lf.BindAddr
	if host == "" || host == "0.0.0.0" {
		host = "localhost" // Connect to localhost for health checks
	}
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get(fmt.Sprintf("http://%s:%d/api/health", host, lf.Port))
	if err != nil {
		return true
	}
	resp.Body.Close()
	return resp.StatusCode != http.StatusOK
}
