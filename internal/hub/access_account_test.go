// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

// browserCredential returns the account cookie a test browser holds.
func (f *passwordHub) browserCredential(client *http.Client) string {
	f.t.Helper()
	origin, err := url.Parse(f.origin)
	if err != nil {
		f.t.Fatal(err)
	}
	for _, cookie := range client.Jar.Cookies(origin) {
		if cookie.Name == accountCookie && cookie.Value != "" {
			return cookie.Value
		}
	}
	f.t.Fatal("the browser holds no account cookie")
	return ""
}

func TestDevicesPageJSON(t *testing.T) {
	f := newPasswordHub(t)
	owner := f.setupOwner()
	f.join(f.createLink(owner, "/access/members/invite"), "alice", "alice password 1")
	alice := f.login("alice", "alice password 1")
	other := f.login("alice", "alice password 1")
	_, terminal, err := issueMemberDevice(context.Background(), f.db, f.memberID("alice"), cliDevice, "Terminal", time.Now())
	if err != nil {
		t.Fatal(err)
	}

	var view devicesView
	t.Run("a member sees their devices without any credential", func(t *testing.T) {
		status, body := f.getJSON(alice, "/access/devices")
		decodeJSON(t, body, &view)
		if status != http.StatusOK || view.Page != "devices" || len(view.Devices) != 4 {
			t.Fatalf("HTTP %d: %s", status, body)
		}
		for _, secret := range []string{f.browserCredential(alice), f.browserCredential(other), terminal} {
			if strings.Contains(body, secret) {
				t.Fatal("the page data contains a device credential")
			}
		}
		current := 0
		for _, d := range view.Devices {
			if d.Current {
				current++
			}
		}
		if current != 1 {
			t.Fatalf("%d devices marked as this browser", current)
		}
		if _, ownerBody := f.getJSON(owner, "/access/devices"); strings.Contains(ownerBody, view.Devices[0].ID) {
			t.Fatal("the owner sees another account's devices")
		}
	})
	t.Run("signing out another device answers the page data", func(t *testing.T) {
		var target string
		for _, d := range view.Devices {
			if !d.Current && d.Kind == "cli" {
				target = d.ID
			}
		}
		status, body := f.postJSON(alice, "/access/devices/"+target+"/revoke", url.Values{})
		var next devicesView
		decodeJSON(t, body, &next)
		if status != http.StatusOK || len(next.Devices) != 3 || next.Notice == "" {
			t.Fatalf("HTTP %d: %s", status, body)
		}
		status, body = f.postJSON(alice, "/access/devices/"+target+"/revoke", url.Values{})
		wantJSONError(t, status, body, http.StatusNotFound, "already signed out")
	})
	t.Run("signing out this browser ends its session", func(t *testing.T) {
		var current string
		for _, d := range view.Devices {
			if d.Current {
				current = d.ID
			}
		}
		status, body := f.postJSON(alice, "/access/devices/"+current+"/revoke", url.Values{})
		if status != http.StatusOK || strings.TrimSpace(body) != `{"SignedOut":true}` {
			t.Fatalf("HTTP %d: %s", status, body)
		}
		if got := f.get(alice, "/access/devices"); got.status != http.StatusSeeOther || got.location != "/login" {
			t.Fatalf("after signing out, GET devices = HTTP %d to %q", got.status, got.location)
		}
	})
	t.Run("plain form posts still redirect", func(t *testing.T) {
		var mine devicesView
		_, body := f.getJSON(other, "/access/devices")
		decodeJSON(t, body, &mine)
		var current, another string
		for _, d := range mine.Devices {
			if d.Current {
				current = d.ID
			} else {
				another = d.ID
			}
		}
		if got := f.post(other, "/access/devices/"+another+"/revoke", url.Values{}); got.status != http.StatusSeeOther || got.location != "/access/devices" {
			t.Fatalf("another device: HTTP %d to %q", got.status, got.location)
		}
		if got := f.post(other, "/access/devices/"+current+"/revoke", url.Values{}); got.status != http.StatusSeeOther || got.location != "/login" {
			t.Fatalf("this browser: HTTP %d to %q", got.status, got.location)
		}
	})
}

func TestChangePasswordJSON(t *testing.T) {
	f := newPasswordHub(t)
	owner := f.setupOwner()
	f.join(f.createLink(owner, "/access/members/invite"), "alice", "alice password 1")
	alice := f.login("alice", "alice password 1")
	elsewhere := f.login("alice", "alice password 1")

	if status, body := f.getJSON(alice, "/access/password"); status != http.StatusOK || !strings.Contains(body, `"change_password"`) {
		t.Fatalf("GET page data = HTTP %d: %s", status, body)
	}
	tests := []struct {
		name       string
		form       url.Values
		wantStatus int
		wantError  string
	}{
		{"a wrong current password", url.Values{"current": {"not it at all"}, "password": {"alice password 2"}, "confirm": {"alice password 2"}},
			http.StatusUnauthorized, "current password is wrong"},
		{"a short new password", url.Values{"current": {"alice password 1"}, "password": {"short"}, "confirm": {"short"}},
			http.StatusBadRequest, "12"},
		{"a mismatched confirmation", url.Values{"current": {"alice password 1"}, "password": {"alice password 2"}, "confirm": {"alice password 3"}},
			http.StatusBadRequest, ""},
	}
	for _, tt := range tests {
		t.Run("refuses "+tt.name+" with a message", func(t *testing.T) {
			status, body := f.postJSON(alice, "/access/password", tt.form)
			wantJSONError(t, status, body, tt.wantStatus, tt.wantError)
			if strings.Contains(body, "alice password") {
				t.Fatal("the answer echoes a password")
			}
		})
	}
	t.Run("a change answers the page data and signs out other browsers", func(t *testing.T) {
		form := url.Values{"current": {"alice password 1"}, "password": {"alice password 2"}, "confirm": {"alice password 2"}}
		status, body := f.postJSON(alice, "/access/password", form)
		var view passwordView
		decodeJSON(t, body, &view)
		if status != http.StatusOK || view.Page != "change_password" || !strings.Contains(view.Notice, "Password changed") {
			t.Fatalf("HTTP %d: %s", status, body)
		}
		if got := f.get(alice, "/access/devices"); got.status != http.StatusOK {
			t.Fatalf("this browser was signed out: HTTP %d", got.status)
		}
		if got := f.get(elsewhere, "/access/devices"); got.status != http.StatusSeeOther {
			t.Fatalf("the other browser is still signed in: HTTP %d", got.status)
		}
	})
}
