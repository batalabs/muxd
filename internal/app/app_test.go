// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package app

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/batalabs/muxd/internal/tools"
)

func TestRunVersion(t *testing.T) {
	var buf bytes.Buffer
	old := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w

	err := Run("v1.2.3-test", CLIConfig{Version: true})

	w.Close()
	os.Stdout = old
	buf.ReadFrom(r)

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	got := buf.String()
	if !strings.Contains(got, "muxd v1.2.3-test") {
		t.Errorf("expected version output, got %q", got)
	}
}

func TestRunRemoteUnreachable(t *testing.T) {
	// Point to a port that nothing is listening on
	err := Run("dev", CLIConfig{Remote: "https://localhost:1", Credential: "test"})

	if err == nil {
		t.Fatal("expected error for unreachable remote")
	}
	if !strings.Contains(err.Error(), "cannot reach") {
		t.Errorf("error = %q, want connection error", err.Error())
	}
}

func TestCLIConfigDefaults(t *testing.T) {
	cfg := CLIConfig{}
	if cfg.Version {
		t.Error("default Version should be false")
	}
	if cfg.Remote != "" {
		t.Error("default Remote should be empty")
	}
	if cfg.Credential != "" {
		t.Error("default Credential should be empty")
	}
}

func TestRemoteURL(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{"localhost:4097", "http://localhost:4097"},
		{"[::1]:4096", "http://[::1]:4096"},
		{"https://hub.example.com/", "https://hub.example.com"},
		{"http://localhost:4096", "http://localhost:4096"},
		{"ftp://hub.example.com", ""},
		{"https://user:password@hub.example.com", ""},
		{"https://hub.example.com/other", ""},
		{"https://hub.example.com?token=fixture", ""},
		{"https://", ""},
	} {
		t.Run(tc.input, func(t *testing.T) {
			got, err := remoteURL(tc.input)
			if got != tc.want || (err == nil) != (tc.want != "") {
				t.Errorf("remoteURL(%q) = %q, %v, want %q", tc.input, got, err, tc.want)
			}
		})
	}
}

func TestSetupTUICallbacks(t *testing.T) {
	// tui.Prog is nil, so the callbacks should handle that gracefully
	setupTUICallbacks()

	if tools.SendConsultResponse == nil {
		t.Error("SendConsultResponse should be set")
	}

	// Call it to verify it doesn't panic with nil Prog
	tools.SendConsultResponse("test-model", "test-response")
}
