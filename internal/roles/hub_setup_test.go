// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package roles

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/batalabs/muxd/internal/hub"
	"github.com/batalabs/muxd/internal/hubtrust"
)

func TestHubSetupNonInteractive(t *testing.T) {
	workspace := t.TempDir()
	tests := []struct {
		name    string
		args    []string
		want    hub.NetworkConfig
		output  []string
		wantErr string
	}{
		{
			name: "built-in TLS on a LAN IP with a worker",
			args: []string{"--address", "192.168.1.10", "--tls", "builtin", "--extra-addresses", "box.lan, 100.64.0.7", "--worker", "--workspace", workspace},
			want: hub.NetworkConfig{TLSMode: hub.TLSBuiltin, PublicOrigin: "https://192.168.1.10:4097", Listen: "192.168.1.10:4097",
				Addresses: []string{"box.lan", "100.64.0.7"}, LocalWorker: true, LocalWorkerWorkspace: workspace},
			output: []string{"fingerprint", "muxd setup https://192.168.1.10:4097 --fingerprint", "muxd hub"},
		},
		{
			name: "own certificate files on a tailnet name",
			args: []string{"--address", "https://box.tail1234.ts.net", "--tls", "files", "--cert", "CERT", "--key", "KEY",
				"--listen", "100.64.0.7:443", "--worker=false"},
			want: hub.NetworkConfig{TLSMode: hub.TLSFiles, PublicOrigin: "https://box.tail1234.ts.net", Listen: "100.64.0.7:443",
				CertFile: "CERT", KeyFile: "KEY"},
			output: []string{"tailscale cert"},
		},
		{
			name:   "plain HTTP on a VPN address warns",
			args:   []string{"--address", "100.101.102.103:4097", "--tls", "http-private", "--worker=false"},
			want:   hub.NetworkConfig{TLSMode: hub.TLSHTTPPrivate, PublicOrigin: "http://100.101.102.103:4097", Listen: "100.101.102.103:4097"},
			output: []string{"WARNING", "unencrypted"},
		},
		{
			name: "behind a reverse proxy",
			args: []string{"--address", "hub.example", "--tls", "proxy", "--worker=false"},
			want: hub.NetworkConfig{TLSMode: hub.TLSProxy, PublicOrigin: "https://hub.example", Listen: "127.0.0.1:4097"},
		},
		{
			name:    "plain HTTP on every interface is refused",
			args:    []string{"--address", "100.101.102.103:4097", "--tls", "http-private", "--listen", "0.0.0.0:4097", "--worker=false"},
			wantErr: "private",
		},
		{
			name:    "an unknown mode is refused",
			args:    []string{"--address", "192.168.1.10", "--tls", "tls13"},
			wantErr: "builtin, files, proxy or http-private",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			isolateProfile(t)
			path := filepath.Join(t.TempDir(), hub.NetworkConfigFile)
			if tc.want.TLSMode == hub.TLSFiles {
				certFile, keyFile := writeHubCertFiles(t)
				for i, arg := range tc.args {
					switch arg {
					case "CERT":
						tc.args[i] = certFile
					case "KEY":
						tc.args[i] = keyFile
					}
				}
				tc.want.CertFile, tc.want.KeyFile = certFile, keyFile
			}
			var out bytes.Buffer
			err := runHubSetup(append([]string{"--non-interactive", "--config", path}, tc.args...), nil, &out, noHubService)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("error = %v, want one mentioning %q", err, tc.wantErr)
				}
				if _, statErr := os.Stat(path); statErr == nil {
					t.Fatal("a refused setup wrote the config file")
				}
				return
			}
			if err != nil {
				t.Fatalf("%v\n%s", err, out.String())
			}
			got, found, err := hub.LoadNetworkConfig(path)
			if err != nil || !found || !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("saved %+v (found=%v err=%v)\nwant  %+v", got, found, err, tc.want)
			}
			for _, text := range tc.output {
				if !strings.Contains(out.String(), text) {
					t.Errorf("output does not mention %q:\n%s", text, out.String())
				}
			}
		})
	}
}

// writeHubCertFiles writes a certificate pair for box.tail1234.ts.net.
func writeHubCertFiles(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()
	certs, err := hub.OpenBuiltinCerts(filepath.Join(dir, "ca"), []string{"box.tail1234.ts.net"})
	if err != nil {
		t.Fatal(err)
	}
	_ = certs
	return filepath.Join(dir, "ca", "server.pem"), filepath.Join(dir, "ca", "server-key.pem")
}

func TestHubSetupInteractiveDefaults(t *testing.T) {
	isolateProfile(t)
	path := filepath.Join(t.TempDir(), hub.NetworkConfigFile)
	workspace := t.TempDir()
	// Address, mode (default built-in), listen (default), extra addresses
	// (none), worker (default yes), project directory.
	answers := "192.168.1.10\n\n\n\n\n" + workspace + "\n"
	var out bytes.Buffer
	if err := runHubSetup([]string{"--config", path}, strings.NewReader(answers), &out, noHubService); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	got, _, err := hub.LoadNetworkConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	want := hub.NetworkConfig{TLSMode: hub.TLSBuiltin, PublicOrigin: "https://192.168.1.10:4097", Listen: "192.168.1.10:4097",
		LocalWorker: true, LocalWorkerWorkspace: workspace}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("saved %+v\nwant  %+v", got, want)
	}
	dir, err := hubTLSDir()
	if err != nil {
		t.Fatal(err)
	}
	certs, err := hub.OpenBuiltinCerts(dir, got.SANs())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), hubtrust.Fingerprint(certs.CA())) {
		t.Fatalf("the wizard did not print the CA fingerprint the Hub will use:\n%s", out.String())
	}

	t.Run("re-running keeps the saved answers as defaults", func(t *testing.T) {
		var again bytes.Buffer
		if err := runHubSetup([]string{"--config", path}, strings.NewReader("\n\n\n\n\n\n"), &again, noHubService); err != nil {
			t.Fatalf("%v\n%s", err, again.String())
		}
		rerun, _, _ := hub.LoadNetworkConfig(path)
		if !reflect.DeepEqual(rerun, want) {
			t.Fatalf("re-run changed the settings: %+v", rerun)
		}
	})
}

// noHubService is a service manager with no systemd, so setup tests never
// offer or install a real service.
func noHubService(string) hubService { return hubService{goos: "test"} }
