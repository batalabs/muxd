// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package roles

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/batalabs/muxd/internal/config"
)

func writeTestHubLock(t *testing.T, lock map[string]any) {
	t.Helper()
	dir, err := config.DataDir()
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(lock)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "hub.lock"), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestLocalRoleConflictMessages(t *testing.T) {
	builtIn := map[string]any{"pid": os.Getpid(), "port": 4097, "bind_addr": "127.0.0.1", "token": "fixture", "local": true}
	standalone := map[string]any{"pid": os.Getpid(), "port": 4097, "bind_addr": "0.0.0.0", "token": "fixture"}
	stale := map[string]any{"pid": 1 << 30, "port": 4097, "bind_addr": "127.0.0.1", "token": "fixture", "local": true}
	for _, tc := range []struct {
		name     string
		lock     map[string]any
		role     string
		conflict string
		stop     string
	}{
		{"names the worker role when no Hub is running", nil, "daemon", "worker is already running", "not running"},
		{"names the Hub role when no Hub is running", nil, "hub", "Hub is already running", "not running"},
		{"ignores a stale discovery file", stale, "hub", "Hub is already running", "not running"},
		{"points to muxd stop for the built-in Hub", builtIn, "hub", "muxd stop", ""},
		{"explains a standalone Hub to muxd start", standalone, "hub", "standalone Hub", "standalone Hub"},
		{"explains a standalone Hub to the worker", standalone, "daemon", "standalone Hub", "standalone Hub"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			profile := t.TempDir()
			t.Setenv("HOME", profile)
			t.Setenv("USERPROFILE", profile)
			if tc.lock != nil {
				writeTestHubLock(t, tc.lock)
			}
			msg := profileConflict(tc.role).Error()
			if !strings.Contains(msg, tc.conflict) {
				t.Errorf("conflict message %q does not contain %q", msg, tc.conflict)
			}
			if strings.Contains(msg, "locked a portion") || strings.Contains(msg, "daemon") {
				t.Errorf("conflict message exposes internals: %q", msg)
			}
			if tc.stop == "" {
				return
			}
			err := StopLocal()
			if err == nil || !strings.Contains(err.Error(), tc.stop) {
				t.Errorf("StopLocal() = %v, want message containing %q", err, tc.stop)
			}
			want := "run muxd to start it"
			if tc.stop == "standalone Hub" {
				want = "standalone Hub"
			}
			if err := OpenDashboard(); err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("OpenDashboard() = %v, want message containing %q", err, want)
			}
		})
	}
}
