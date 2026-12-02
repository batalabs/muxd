// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"context"
	"net/http"
	"testing"
	"time"
)

func TestBrowserDeviceLabel(t *testing.T) {
	tests := []struct {
		name, ua, want string
	}{
		{"chrome on windows", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36", "Chrome on Windows"},
		{"edge is not chrome", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36 Edg/131.0.0.0", "Edge on Windows"},
		{"firefox on linux", "Mozilla/5.0 (X11; Linux x86_64; rv:133.0) Gecko/20100101 Firefox/133.0", "Firefox on Linux"},
		{"safari on macos", "Mozilla/5.0 (Macintosh; Intel Mac OS X 14_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Safari/605.1.15", "Safari on macOS"},
		{"safari on iphone is not macos", "Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Mobile/15E148 Safari/604.1", "Safari on iPhone"},
		{"chrome on android is not linux", "Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Mobile Safari/537.36", "Chrome on Android"},
		{"unknown browser with a known os", "SomeAgent/1.0 (Windows NT 10.0)", "Browser on Windows"},
		{"empty header", "", "Browser"},
		{"script never echoes", "<script>alert(1)</script>", "Browser"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := browserDeviceLabel(tc.ua); got != tc.want {
				t.Fatalf("browserDeviceLabel(%q) = %q, want %q", tc.ua, got, tc.want)
			}
		})
	}
}

func TestDevicesPage_SignInTimeAndLabel(t *testing.T) {
	f := newPasswordHub(t)
	owner := f.setupOwner()
	before := time.Now().Add(-time.Second)
	if _, _, err := issueMemberDevice(context.Background(), f.db, f.memberID("owner"), browserDevice,
		browserDeviceLabel("Mozilla/5.0 (X11; Linux x86_64; rv:133.0) Gecko/20100101 Firefox/133.0"), time.Now()); err != nil {
		t.Fatal(err)
	}
	status, body := f.getJSON(owner, "/access/devices")
	var view devicesView
	decodeJSON(t, body, &view)
	if status != http.StatusOK || len(view.Devices) != 2 {
		t.Fatalf("HTTP %d: %s", status, body)
	}
	labels := map[string]bool{}
	for _, d := range view.Devices {
		labels[d.Label] = true
		signedIn, err := time.Parse(time.RFC3339, d.SignedIn)
		if err != nil || signedIn.Before(before.Truncate(time.Second)) || signedIn.After(time.Now()) {
			t.Fatalf("device %s signed in at %q: %v", d.ID, d.SignedIn, err)
		}
	}
	if !labels["Firefox on Linux"] {
		t.Fatalf("labels = %v, want the browser and OS of the Firefox sign-in", labels)
	}
}
