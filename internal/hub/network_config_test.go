// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func envMap(values map[string]string) func(string) string {
	return func(key string) string { return values[key] }
}

func TestResolveNetwork(t *testing.T) {
	tests := []struct {
		name    string
		file    NetworkConfig
		env     map[string]string
		want    NetworkConfig
		wantErr string
	}{
		{
			name: "env-only setup stays behind the reverse proxy",
			env:  map[string]string{"MUXD_HUB_PUBLIC_ORIGIN": "https://hub.example"},
			want: NetworkConfig{TLSMode: TLSProxy, PublicOrigin: "https://hub.example", Listen: "127.0.0.1:4097"},
		},
		{
			name: "MUXD_HUB_PORT still moves the proxy listener",
			env:  map[string]string{"MUXD_HUB_PUBLIC_ORIGIN": "https://hub.example", "MUXD_HUB_PORT": "5000"},
			want: NetworkConfig{TLSMode: TLSProxy, PublicOrigin: "https://hub.example", Listen: "127.0.0.1:5000"},
		},
		{
			name:    "missing origin names the variable",
			env:     map[string]string{},
			wantErr: "MUXD_HUB_PUBLIC_ORIGIN",
		},
		{
			name: "a listen address without a mode selects built-in TLS",
			env:  map[string]string{"MUXD_HUB_PUBLIC_ORIGIN": "https://192.168.1.10:4097", "MUXD_HUB_LISTEN": "0.0.0.0:4097"},
			want: NetworkConfig{TLSMode: TLSBuiltin, PublicOrigin: "https://192.168.1.10:4097", Listen: "0.0.0.0:4097"},
		},
		{
			name: "built-in TLS listens on the origin IP and port by default",
			env:  map[string]string{"MUXD_HUB_TLS": "builtin", "MUXD_HUB_PUBLIC_ORIGIN": "https://100.64.0.7:4443"},
			want: NetworkConfig{TLSMode: TLSBuiltin, PublicOrigin: "https://100.64.0.7:4443", Listen: "100.64.0.7:4443"},
		},
		{
			name: "built-in TLS with a name listens on every interface",
			env:  map[string]string{"MUXD_HUB_TLS": "builtin", "MUXD_HUB_PUBLIC_ORIGIN": "https://box.tail1234.ts.net"},
			want: NetworkConfig{TLSMode: TLSBuiltin, PublicOrigin: "https://box.tail1234.ts.net", Listen: "0.0.0.0:443"},
		},
		{
			name: "extra addresses are split and trimmed",
			env: map[string]string{"MUXD_HUB_TLS": "builtin", "MUXD_HUB_PUBLIC_ORIGIN": "https://192.168.1.10:4097",
				"MUXD_HUB_ADDRESSES": " box.lan, 100.64.0.7 ,,"},
			want: NetworkConfig{TLSMode: TLSBuiltin, PublicOrigin: "https://192.168.1.10:4097", Listen: "192.168.1.10:4097",
				Addresses: []string{"box.lan", "100.64.0.7"}},
		},
		{
			name: "the config file supplies settings and env overrides them",
			file: NetworkConfig{TLSMode: TLSBuiltin, PublicOrigin: "https://192.168.1.10:4097", Listen: "192.168.1.10:4097", LocalWorker: true},
			env:  map[string]string{"MUXD_HUB_LISTEN": "0.0.0.0:4097"},
			want: NetworkConfig{TLSMode: TLSBuiltin, PublicOrigin: "https://192.168.1.10:4097", Listen: "0.0.0.0:4097", LocalWorker: true},
		},
		{
			name:    "files mode needs both paths",
			env:     map[string]string{"MUXD_HUB_TLS": "files", "MUXD_HUB_PUBLIC_ORIGIN": "https://box.tail1234.ts.net", "MUXD_HUB_TLS_CERT": "/c.pem"},
			wantErr: "MUXD_HUB_TLS_KEY",
		},
		{
			name: "files mode with both paths",
			env: map[string]string{"MUXD_HUB_TLS": "files", "MUXD_HUB_PUBLIC_ORIGIN": "https://box.tail1234.ts.net",
				"MUXD_HUB_TLS_CERT": "/c.pem", "MUXD_HUB_TLS_KEY": "/k.pem", "MUXD_HUB_LISTEN": "100.64.0.7:443"},
			want: NetworkConfig{TLSMode: TLSFiles, PublicOrigin: "https://box.tail1234.ts.net", Listen: "100.64.0.7:443",
				CertFile: "/c.pem", KeyFile: "/k.pem"},
		},
		{
			name:    "an unknown mode is refused",
			env:     map[string]string{"MUXD_HUB_TLS": "tls13", "MUXD_HUB_PUBLIC_ORIGIN": "https://hub.example"},
			wantErr: "MUXD_HUB_TLS",
		},
		{
			name:    "TLS modes need an HTTPS origin",
			env:     map[string]string{"MUXD_HUB_TLS": "builtin", "MUXD_HUB_PUBLIC_ORIGIN": "http://192.168.1.10:4097"},
			wantErr: "https://",
		},
		{
			name:    "proxy mode stays on loopback",
			env:     map[string]string{"MUXD_HUB_TLS": "proxy", "MUXD_HUB_PUBLIC_ORIGIN": "https://hub.example", "MUXD_HUB_LISTEN": "0.0.0.0:4097"},
			wantErr: "loopback",
		},
		{
			name: "plain HTTP on a Tailscale address",
			env:  map[string]string{"MUXD_HUB_TLS": "http-private", "MUXD_HUB_PUBLIC_ORIGIN": "http://100.101.102.103:4097"},
			want: NetworkConfig{TLSMode: TLSHTTPPrivate, PublicOrigin: "http://100.101.102.103:4097", Listen: "100.101.102.103:4097"},
		},
		{
			name:    "plain HTTP needs an http origin",
			env:     map[string]string{"MUXD_HUB_TLS": "http-private", "MUXD_HUB_PUBLIC_ORIGIN": "https://100.101.102.103:4097"},
			wantErr: "http://",
		},
		{
			name: "plain HTTP refuses every interface",
			env: map[string]string{"MUXD_HUB_TLS": "http-private", "MUXD_HUB_PUBLIC_ORIGIN": "http://box.tail1234.ts.net:4097",
				"MUXD_HUB_LISTEN": "0.0.0.0:4097"},
			wantErr: "private",
		},
		{
			name: "plain HTTP refuses a public bind address",
			env: map[string]string{"MUXD_HUB_TLS": "http-private", "MUXD_HUB_PUBLIC_ORIGIN": "http://box.example:4097",
				"MUXD_HUB_LISTEN": "203.0.113.5:4097"},
			wantErr: "private",
		},
		{
			name:    "plain HTTP refuses a public origin IP",
			env:     map[string]string{"MUXD_HUB_TLS": "http-private", "MUXD_HUB_PUBLIC_ORIGIN": "http://8.8.8.8:4097", "MUXD_HUB_LISTEN": "10.0.0.2:4097"},
			wantErr: "private",
		},
		{
			name:    "a malformed listen address is refused",
			env:     map[string]string{"MUXD_HUB_TLS": "builtin", "MUXD_HUB_PUBLIC_ORIGIN": "https://192.168.1.10", "MUXD_HUB_LISTEN": "192.168.1.10"},
			wantErr: "MUXD_HUB_LISTEN",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ResolveNetwork(tc.file, envMap(tc.env))
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("error = %v, want one mentioning %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %+v\nwant %+v", got, tc.want)
			}
		})
	}
}

func TestAllowedPlainHTTPAddress(t *testing.T) {
	tests := []struct {
		addr string
		want bool
	}{
		{"127.0.0.1", true}, {"::1", true}, {"10.1.2.3", true}, {"172.16.0.1", true}, {"192.168.0.10", true},
		{"100.64.0.1", true}, {"100.127.255.254", true}, {"fd7a:115c:a1e0::1", true}, {"fe80::1", true}, {"169.254.1.1", true},
		{"100.128.0.1", false}, {"8.8.8.8", false}, {"0.0.0.0", false}, {"::", false}, {"2001:db8::1", false}, {"box.lan", false},
	}
	for _, tc := range tests {
		t.Run(tc.addr, func(t *testing.T) {
			if got := allowedPlainHTTPAddress(tc.addr); got != tc.want {
				t.Fatalf("allowedPlainHTTPAddress(%q) = %v, want %v", tc.addr, got, tc.want)
			}
		})
	}
}

func TestNetworkConfigFileRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "conf", "hub-network.json")
	if _, found, err := LoadNetworkConfig(path); err != nil || found {
		t.Fatalf("missing file: found=%v err=%v", found, err)
	}
	want := NetworkConfig{TLSMode: TLSFiles, PublicOrigin: "https://box.tail1234.ts.net", Listen: "100.64.0.7:443",
		CertFile: "/etc/c.pem", KeyFile: "/etc/k.pem", Addresses: []string{"box"}, LocalWorker: true, LocalWorkerWorkspace: "/srv/proj"}
	if err := SaveNetworkConfig(path, want); err != nil {
		t.Fatal(err)
	}
	got, found, err := LoadNetworkConfig(path)
	if err != nil || !found || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v found=%v err=%v", got, found, err)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("config file mode = %v, %v", info.Mode().Perm(), err)
		}
	}
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LoadNetworkConfig(path); err == nil || !strings.Contains(err.Error(), path) {
		t.Fatalf("a broken file should name its path, got %v", err)
	}
}

func TestNetworkSANs(t *testing.T) {
	cfg := NetworkConfig{PublicOrigin: "https://Box.Tail1234.ts.net:4443", Addresses: []string{"192.168.1.10", "box.lan", "BOX.LAN", "[fd00::5]"}}
	want := []string{"box.tail1234.ts.net", "192.168.1.10", "box.lan", "fd00::5"}
	if got := cfg.SANs(); !reflect.DeepEqual(got, want) {
		t.Fatalf("SANs = %v, want %v", got, want)
	}
}
