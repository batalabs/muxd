// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/batalabs/muxd/internal/config"
)

const hubLockfileName = "hub.lock"

func writeHubLockfile(port int, token, bindAddr string, local bool) error {
	dir, err := config.DataDir()
	if err != nil {
		return fmt.Errorf("data dir: %w", err)
	}
	data := map[string]any{
		"pid":        os.Getpid(),
		"port":       port,
		"bind_addr":  bindAddr,
		"token":      token,
		"local":      local,
		"started_at": time.Now().Format(time.RFC3339),
	}
	b, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return fmt.Errorf("marshaling hub lockfile: %w", err)
	}
	path := fmt.Sprintf("%s/%s", dir, hubLockfileName)
	if err := os.WriteFile(path, b, 0o600); err != nil {
		return fmt.Errorf("writing hub lockfile: %w", err)
	}
	// WriteFile keeps the mode of an existing file; the lockfile holds the token.
	if err := os.Chmod(path, 0o600); err != nil {
		return fmt.Errorf("restricting hub lockfile: %w", err)
	}
	return nil
}

// HubLockfile holds the data persisted in the hub lockfile.
type HubLockfile struct {
	PID      int    `json:"pid"`
	Port     int    `json:"port"`
	BindAddr string `json:"bind_addr"`
	Token    string `json:"token"`
	Local    bool   `json:"local"`
}

// ReadHubLockfile reads the hub lockfile from the data directory.
func ReadHubLockfile() (*HubLockfile, error) {
	dir, err := config.DataDir()
	if err != nil {
		return nil, fmt.Errorf("data dir: %w", err)
	}
	data, err := os.ReadFile(fmt.Sprintf("%s/%s", dir, hubLockfileName))
	if err != nil {
		return nil, fmt.Errorf("reading hub lockfile: %w", err)
	}
	var lf HubLockfile
	if err := json.Unmarshal(data, &lf); err != nil {
		return nil, fmt.Errorf("parsing hub lockfile: %w", err)
	}
	return &lf, nil
}

func removeHubLockfile() error {
	dir, err := config.DataDir()
	if err != nil {
		return fmt.Errorf("data dir: %w", err)
	}
	p := fmt.Sprintf("%s/%s", dir, hubLockfileName)
	if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("removing hub lockfile: %w", err)
	}
	return nil
}
