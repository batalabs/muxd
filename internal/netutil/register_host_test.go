// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package netutil

import "testing"

func TestPickRegistrationHost_explicitBind(t *testing.T) {
	got := PickRegistrationHost("192.168.1.50", "http://192.168.1.1:4097")
	if got != "192.168.1.50" {
		t.Fatalf("got %q", got)
	}
}

func TestSameIPv4Prefix(t *testing.T) {
	if !sameIPv4Prefix("192.168.1.73", "192.168.1.74") {
		t.Fatal("expected same /24")
	}
	if sameIPv4Prefix("172.22.176.1", "192.168.1.74") {
		t.Fatal("expected different subnet")
	}
}

func TestIsLikelyVirtual(t *testing.T) {
	if !isLikelyVirtual("172.22.176.1") {
		t.Fatal("172.22.176.1 should be virtual")
	}
	if isLikelyVirtual("192.168.1.73") {
		t.Fatal("192.168.1.73 should not be virtual")
	}
}

func TestHostFromURL(t *testing.T) {
	if got := HostFromHubURL("http://192.168.1.74:4097"); got != "192.168.1.74" {
		t.Fatalf("got %q", got)
	}
}
