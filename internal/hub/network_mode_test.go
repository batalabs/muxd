// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestValidRequestByMode(t *testing.T) {
	tests := []struct {
		name     string
		mode     TLSMode
		tls      bool
		remote   string
		host     string
		forwardd string
		want     bool
	}{
		{name: "proxy: loopback proxy with forwarded HTTPS", mode: TLSProxy, remote: "127.0.0.1:5000", host: "hub.example", forwardd: "https", want: true},
		{name: "proxy: zero mode behaves as proxy", mode: "", remote: "127.0.0.1:5000", host: "hub.example", forwardd: "https", want: true},
		{name: "proxy: forwarded HTTPS from outside loopback", mode: TLSProxy, remote: "192.0.2.20:5000", host: "hub.example", forwardd: "https"},
		{name: "proxy: plain request", mode: TLSProxy, remote: "127.0.0.1:5000", host: "hub.example"},
		{name: "builtin: HTTPS on its own listener", mode: TLSBuiltin, tls: true, remote: "192.168.1.20:5000", host: "hub.example", want: true},
		{name: "builtin: wrong host", mode: TLSBuiltin, tls: true, remote: "192.168.1.20:5000", host: "evil.example"},
		{name: "builtin: forwarded header never stands in for TLS", mode: TLSBuiltin, remote: "127.0.0.1:5000", host: "hub.example", forwardd: "https"},
		{name: "files: HTTPS on its own listener", mode: TLSFiles, tls: true, remote: "100.64.0.9:5000", host: "hub.example", want: true},
		{name: "http-private: plain HTTP with the right host", mode: TLSHTTPPrivate, remote: "100.64.0.9:5000", host: "hub.example", want: true},
		{name: "http-private: wrong host", mode: TLSHTTPPrivate, remote: "100.64.0.9:5000", host: "other.example"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			accounts := hubAccounts{host: "hub.example", mode: tc.mode}
			req := httptest.NewRequest(http.MethodGet, "http://"+tc.host+"/", nil)
			req.RemoteAddr = tc.remote
			if tc.tls {
				req.TLS = &tls.ConnectionState{}
			}
			if tc.forwardd != "" {
				req.Header.Set("X-Forwarded-Proto", tc.forwardd)
			}
			if got := accounts.validRequest(req); got != tc.want {
				t.Fatalf("validRequest = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestAccountCookiesByMode(t *testing.T) {
	tests := []struct {
		mode       TLSMode
		wantName   string
		wantSecure bool
	}{
		{TLSProxy, "__Host-muxd_session", true},
		{TLSBuiltin, "__Host-muxd_session", true},
		{TLSFiles, "__Host-muxd_session", true},
		{TLSHTTPPrivate, "muxd_session", false},
	}
	for _, tc := range tests {
		t.Run(string(tc.mode), func(t *testing.T) {
			accounts := &hubAccounts{mode: tc.mode}
			rec := httptest.NewRecorder()
			accounts.setCookie(rec, accountCookie, "secret", 60)
			cookies := rec.Result().Cookies()
			if len(cookies) != 1 {
				t.Fatalf("got %d cookies", len(cookies))
			}
			c := cookies[0]
			if c.Name != tc.wantName || c.Secure != tc.wantSecure || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Path != "/" {
				t.Fatalf("cookie = %+v", c)
			}
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.AddCookie(c)
			if got, err := accounts.cookie(req, accountCookie); err != nil || got != "secret" {
				t.Fatalf("reading the cookie back: %q, %v", got, err)
			}
			if tc.mode != TLSHTTPPrivate {
				req := httptest.NewRequest(http.MethodGet, "/", nil)
				req.AddCookie(&http.Cookie{Name: "muxd_session", Value: "forged"})
				if _, err := accounts.cookie(req, accountCookie); err == nil {
					t.Fatal("an HTTPS Hub accepted the non-__Host- cookie name")
				}
			}
		})
	}
}

func TestClientKeyTrustsForwardedOnlyBehindTheProxy(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/auth/device/begin", nil)
	req.RemoteAddr = "127.0.0.1:5000"
	req.Header.Set("X-Forwarded-For", "203.0.113.7")
	if got := clientKey(req, true); got != "203.0.113.7" {
		t.Fatalf("behind the proxy clientKey = %q", got)
	}
	if got := clientKey(req, false); got != "127.0.0.1" {
		t.Fatalf("a direct Hub must ignore X-Forwarded-For, got %q", got)
	}
}

func TestEnablePasswordAccountsChecksOriginForMode(t *testing.T) {
	tests := []struct {
		mode    TLSMode
		origin  string
		wantErr bool
	}{
		{TLSProxy, "https://hub.example", false},
		{TLSProxy, "http://hub.example", true},
		{TLSBuiltin, "https://192.168.1.10:4097", false},
		{TLSHTTPPrivate, "http://100.64.0.7:4097", false},
		{TLSHTTPPrivate, "https://100.64.0.7:4097", true},
	}
	for _, tc := range tests {
		t.Run(string(tc.mode)+" "+tc.origin, func(t *testing.T) {
			h := NewHub(openIdentityTestDB(t), nil, nil, "")
			h.SetNetwork(Network{Config: NetworkConfig{TLSMode: tc.mode, PublicOrigin: tc.origin}})
			_, err := h.EnablePasswordAccounts(t.Context(), tc.origin)
			if (err != nil) != tc.wantErr {
				t.Fatalf("error = %v, wantErr %v", err, tc.wantErr)
			}
			if err == nil && h.accounts.mode != tc.mode {
				t.Fatalf("accounts mode = %q, want %q", h.accounts.mode, tc.mode)
			}
			if err == nil && !tc.mode.Direct() && h.bindAddr != "127.0.0.1" {
				t.Fatalf("proxy mode bind = %q", h.bindAddr)
			}
		})
	}
}

func TestOIDCRefusesPlainHTTPMode(t *testing.T) {
	h := NewHub(openIdentityTestDB(t), nil, nil, "")
	h.SetNetwork(Network{Config: NetworkConfig{TLSMode: TLSHTTPPrivate, PublicOrigin: "http://100.64.0.7:4097"}})
	err := h.EnableAccounts(t.Context(), AccountConfig{Origin: "http://100.64.0.7:4097", Issuer: "https://id.example", ClientID: "c", OwnerSubject: "o"})
	if err == nil || !strings.Contains(err.Error(), "HTTPS") {
		t.Fatalf("error = %v", err)
	}
}
