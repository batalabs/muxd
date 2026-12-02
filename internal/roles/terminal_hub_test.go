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
	"github.com/batalabs/muxd/internal/hub"
)

func TestTerminalHubAddresses(t *testing.T) {
	for _, item := range []struct{ input, expected string }{
		{"localhost", "localhost"},
		{"127.0.0.1", "localhost"},
		{"::1", "localhost"},
		{"http://localhost:4097", "http://localhost:4097"},
		{"localhost:4097", "http://localhost:4097"},
		{"https://localhost:8443", "https://localhost:8443"},
		{"HTTPS://TEAM.EXAMPLE/", "https://team.example"},
		{"team.example", "https://team.example"},
		{"192.0.2.20:8443", "https://192.0.2.20:8443"},
		{"2001:db8::20", "https://[2001:db8::20]"},
		{"http://team.example", "http://team.example"}, // plain HTTP: checked at sign-in
		{"http://100.64.0.7:4097", "http://100.64.0.7:4097"},
		{"https://team.example/foo", ""},
		{"https://user:password@team.example", ""},
		{"team.example:99999", ""},
	} {
		result, err := normalizeTerminalHub(item.input)
		if result != item.expected || (err != nil) != (item.expected == "") {
			t.Errorf("normalizeTerminalHub(%q) = %q, %v, want %q", item.input, result, err, item.expected)
		}
	}
}

func TestLocalTerminalHub(t *testing.T) {
	for target, want := range map[string]bool{
		"localhost": true, "http://localhost:4097": true, "http://127.0.0.1:4097": true, "http://[::1]:4097": true,
		"http://100.64.0.7:4097": false, "http://team.example": false, "https://127.0.0.1:4097": false,
	} {
		if got := LocalTerminalHub(target); got != want {
			t.Errorf("LocalTerminalHub(%q) = %v, want %v", target, got, want)
		}
	}
}

func TestCheckPlainHTTPHub(t *testing.T) {
	var out strings.Builder
	if err := checkPlainHTTPHub(t.Context(), "http://100.64.0.7:4097", &out); err != nil || !strings.Contains(out.String(), "plain HTTP") {
		t.Fatalf("a VPN address was refused or not warned about: %v %q", err, out.String())
	}
	if err := checkPlainHTTPHub(t.Context(), "http://203.0.113.9:4097", &out); err == nil {
		t.Fatal("plain HTTP to a public address was allowed")
	}
}

func TestLocalStartupDistinguishesStandaloneHub(t *testing.T) {
	profile := t.TempDir()
	t.Setenv("HOME", profile)
	t.Setenv("USERPROFILE", profile)
	dataDir, err := config.DataDir()
	if err != nil {
		t.Fatal(err)
	}
	lock := hub.HubLockfile{PID: os.Getpid(), Port: 4097, BindAddr: "127.0.0.1", Token: "fixture"}
	write := func() {
		t.Helper()
		data, err := json.Marshal(lock)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dataDir, "hub.lock"), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write()
	if _, err := checkLocalHubPort(""); err == nil || !strings.Contains(err.Error(), "standalone Hub") {
		t.Fatalf("expected a clear conflict for a standalone Hub, got %v", err)
	}
	lock.Local = true
	write()
	if ready, err := checkLocalHubPort("4097"); err != nil || !ready {
		t.Fatalf("the built-in Hub did not pass discovery: %v", err)
	}
}
