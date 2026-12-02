// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package roles

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/batalabs/muxd/internal/hub"
)

func TestSharedHubConfigReadsTheNetworkFile(t *testing.T) {
	tests := []struct {
		name     string
		file     string
		env      map[string]string
		wantMode hub.TLSMode
		wantErr  string
		wantAddr string
	}{
		{name: "no file keeps the proxy listener on MUXD_HUB_PORT", env: map[string]string{"MUXD_HUB_PUBLIC_ORIGIN": "https://hub.example", "MUXD_HUB_PORT": "8090"},
			wantMode: hub.TLSProxy, wantAddr: "127.0.0.1:8090"},
		{name: "an invalid MUXD_HUB_PORT is refused", env: map[string]string{"MUXD_HUB_PUBLIC_ORIGIN": "https://hub.example", "MUXD_HUB_PORT": "70000"},
			wantErr: "MUXD_HUB_PORT"},
		{name: "the file selects built-in TLS without any variable",
			file:     `{"tls_mode":"builtin","public_origin":"https://192.168.1.10:4097","listen":"0.0.0.0:4097"}`,
			wantMode: hub.TLSBuiltin, wantAddr: "0.0.0.0:4097"},
		{name: "a variable overrides the file",
			file:     `{"tls_mode":"builtin","public_origin":"https://192.168.1.10:4097","listen":"0.0.0.0:4097"}`,
			env:      map[string]string{"MUXD_HUB_LISTEN": "192.168.1.10:4097"},
			wantMode: hub.TLSBuiltin, wantAddr: "192.168.1.10:4097"},
		{name: "a broken file is reported", file: `{"tls_mode":`, wantErr: hub.NetworkConfigFile},
		{name: "no origin anywhere points at the wizard", wantErr: "muxd hub setup"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), hub.NetworkConfigFile)
			if tc.file != "" {
				if err := os.WriteFile(path, []byte(tc.file), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			settings, err := sharedHubConfigFrom(path, func(key string) string { return tc.env[key] })
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("error = %v, want one mentioning %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if settings.network.TLSMode != tc.wantMode || settings.network.Listen != tc.wantAddr {
				t.Fatalf("network = %+v", settings.network)
			}
		})
	}
}

func TestRunHubResetPassword(t *testing.T) {
	tests := []struct {
		name   string
		origin string
		args   []string
		want   string
	}{
		{"needs exactly one username", "https://hub.example", nil, "usage"},
		{"rejects flags as usernames", "https://hub.example", []string{"--help"}, "usage"},
		{"needs the public origin", "", []string{"owner"}, "MUXD_HUB_PUBLIC_ORIGIN"},
		{"reports an unknown account", "https://hub.example", []string{"owner"}, "no password account"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("MUXD_HUB_PUBLIC_ORIGIN", tt.origin)
			err := RunHubResetPassword(tt.args, io.Discard)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("RunHubResetPassword(%q) = %v, want an error mentioning %q", tt.args, err, tt.want)
			}
		})
	}
}
