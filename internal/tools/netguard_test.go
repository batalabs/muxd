// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tools

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
)

// allowLocalNetwork lets the calling test reach httptest servers on loopback.
// Tests in this package do not run in parallel, so the toggle cannot leak
// into a test that expects blocking.
func allowLocalNetwork(t *testing.T) {
	t.Helper()
	allowPrivateNetwork.Store(true)
	t.Cleanup(func() { allowPrivateNetwork.Store(false) })
}

func TestIsPrivateAddr(t *testing.T) {
	tests := []struct {
		addr string
		want bool
	}{
		{"127.0.0.1", true},
		{"127.8.9.10", true},
		{"::1", true},
		{"169.254.169.254", true},
		{"fe80::1", true},
		{"fe80::1%eth0", true},
		{"10.0.0.5", true},
		{"172.16.3.4", true},
		{"192.168.1.1", true},
		{"fd00::1", true},
		{"0.0.0.0", true},
		{"0.1.2.3", true},
		{"::", true},
		{"100.64.0.1", true},
		{"100.127.255.254", true},
		{"::ffff:127.0.0.1", true},
		{"::ffff:10.1.2.3", true},
		{"224.0.0.1", true},
		{"8.8.8.8", false},
		{"1.1.1.1", false},
		{"100.128.0.1", false},
		{"172.32.0.1", false},
		{"2606:4700:4700::1111", false},
	}
	for _, tt := range tests {
		t.Run(tt.addr, func(t *testing.T) {
			if got := isPrivateAddr(netip.MustParseAddr(tt.addr)); got != tt.want {
				t.Errorf("isPrivateAddr(%s) = %v, want %v", tt.addr, got, tt.want)
			}
		})
	}
}

func TestGuardDial(t *testing.T) {
	tests := []struct {
		name    string
		address string
		blocked bool
	}{
		{"loopback", "127.0.0.1:80", true},
		{"metadata", "169.254.169.254:80", true},
		{"ipv6 loopback", "[::1]:443", true},
		{"rfc1918", "192.168.0.10:8080", true},
		{"public", "93.184.215.14:443", false},
		{"public ipv6", "[2606:4700::1]:443", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := guardDial("tcp", tt.address, nil)
			var pe *PrivateAddressError
			if got := errors.As(err, &pe); got != tt.blocked {
				t.Fatalf("guardDial(%s) = %v, blocked want %v", tt.address, err, tt.blocked)
			}
		})
	}
}

func TestCheckPublicURL(t *testing.T) {
	tests := []struct {
		url     string
		blocked bool
	}{
		{"http://localhost:8080/", true},
		{"http://LOCALHOST./", true},
		{"http://api.localhost/", true},
		{"http://127.0.0.1/", true},
		{"http://[::1]:9000/", true},
		{"http://169.254.169.254/latest/meta-data/", true},
		{"http://10.0.0.1/", true},
		{"https://example.com/", false},
		{"https://93.184.215.14/", false},
	}
	for _, tt := range tests {
		t.Run(tt.url, func(t *testing.T) {
			err := checkPublicURL(tt.url)
			if (err != nil) != tt.blocked {
				t.Fatalf("checkPublicURL(%s) = %v, blocked want %v", tt.url, err, tt.blocked)
			}
			if err != nil && !strings.Contains(err.Error(), "muxd does not fetch private or local network addresses (") {
				t.Errorf("unexpected error text: %v", err)
			}
		})
	}
}

func TestNetworkTools_blockLocalAddresses(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("internal secret"))
	}))
	t.Cleanup(srv.Close)

	tests := []struct {
		name string
		tool ToolDef
		url  string
	}{
		{"web_fetch loopback server", webFetchTool(), srv.URL},
		{"web_fetch metadata", webFetchTool(), "http://169.254.169.254/latest/meta-data/"},
		{"web_fetch localhost name", webFetchTool(), strings.Replace(srv.URL, "127.0.0.1", "localhost", 1)},
		{"web_fetch private range", webFetchTool(), "http://10.255.255.1/"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := tt.tool.Execute(map[string]any{"url": tt.url}, nil)
			if err == nil || !strings.Contains(err.Error(), "muxd does not fetch private or local network addresses") {
				t.Fatalf("err = %v, want private address refusal (output %q)", err, out)
			}
			if strings.Contains(out, "internal secret") {
				t.Fatal("response body leaked")
			}
		})
	}
}

// TestPublicTransport_dialHook checks the dial-time guard on its own, past the
// URL pre-check, as a DNS-rebinding or redirect target would reach it.
func TestPublicTransport_dialHook(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	t.Cleanup(srv.Close)

	resp, err := (&http.Client{Transport: publicTransport}).Get(srv.URL)
	if err == nil {
		resp.Body.Close()
		t.Fatal("expected the dial hook to refuse a loopback connection")
	}
	var pe *PrivateAddressError
	if !errors.As(err, &pe) {
		t.Fatalf("err = %v, want *PrivateAddressError", err)
	}
}

// http_request asks before it runs (except in full-auto, where bash can
// reach local addresses anyway), so it may call a local dev server.
func TestHTTPRequest_reachesLocalAddresses(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("hello"))
	}))
	t.Cleanup(srv.Close)

	out, err := httpRequestTool().Execute(map[string]any{"url": srv.URL}, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(out, "HTTP 200") || !strings.Contains(out, "hello") {
		t.Errorf("unexpected output: %s", out)
	}
}
