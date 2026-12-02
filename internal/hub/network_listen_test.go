// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"context"
	"database/sql"
	"fmt"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/batalabs/muxd/internal/hubtrust"
	"github.com/batalabs/muxd/internal/store"
)

// freePort reserves a loopback port for a Hub that must know its origin
// before it listens.
func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

// startDirectHub runs a password Hub on its own listener in mode.
func startDirectHub(t *testing.T, mode TLSMode) (*Hub, string, PasswordStart) {
	t.Helper()
	port := freePort(t)
	scheme := "https"
	if mode == TLSHTTPPrivate {
		scheme = "http"
	}
	origin := fmt.Sprintf("%s://127.0.0.1:%d", scheme, port)
	cfg, err := ResolveNetwork(NetworkConfig{TLSMode: mode, PublicOrigin: origin}, func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	network := Network{Config: cfg}
	if mode == TLSBuiltin {
		certs, err := OpenBuiltinCerts(t.TempDir(), cfg.SANs())
		if err != nil {
			t.Fatal(err)
		}
		network.Certs = certs
	}
	h := NewHub(openIdentityTestDB(t), nil, nil, "")
	storeDB, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "hub-store.db"))
	if err != nil {
		t.Fatal(err)
	}
	hubStore, err := store.NewFromDB(storeDB)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = hubStore.Close() })
	h.SetStore(hubStore)
	h.SetNetwork(network)
	h.SetBindAddress("127.0.0.1")
	start, err := h.EnablePasswordAccounts(context.Background(), origin)
	if err != nil {
		t.Fatal(err)
	}
	h.accounts.password.params = fastArgon2Params
	done := make(chan error, 1)
	go func() { done <- h.Start(port) }()
	select {
	case <-h.Ready():
	case err := <-done:
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = h.Shutdown(ctx)
		<-done
	})
	return h, origin, start
}

func directBrowser(t *testing.T, transport http.RoundTripper) *http.Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Client{Jar: jar, Transport: transport, Timeout: 20 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func createOwner(t *testing.T, client *http.Client, origin, code string) *http.Response {
	t.Helper()
	form := url.Values{"code": {code}, "username": {"owner"}, "password": {ownerPassword}, "confirm": {ownerPassword}}
	req, err := http.NewRequest(http.MethodPost, origin+"/setup", strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", origin)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp
}

func TestBuiltinTLSHubServesHTTPSDirectly(t *testing.T) {
	h, origin, start := startDirectHub(t, TLSBuiltin)
	ca := h.network.Certs.(*BuiltinCerts).CA()

	if _, err := hubtrust.Probe(context.Background(), origin, nil); err == nil {
		t.Fatal("a private CA should not be trusted before it is pinned")
	}
	browser := directBrowser(t, hubtrust.TransportFor(origin, ca))
	resp := createOwner(t, browser, origin, start.SetupCode)
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("setup status = %d", resp.StatusCode)
	}
	var session *http.Cookie
	for _, c := range resp.Cookies() {
		if c.Name == "__Host-muxd_session" {
			session = c
		}
	}
	if session == nil || !session.Secure {
		t.Fatalf("setup cookies = %v, want a Secure __Host- session", resp.Cookies())
	}
	home, err := browser.Get(origin + "/")
	if err != nil {
		t.Fatal(err)
	}
	home.Body.Close()
	if home.StatusCode != http.StatusOK {
		t.Fatalf("dashboard status = %d", home.StatusCode)
	}

	plain := &http.Client{Timeout: 5 * time.Second}
	if resp, err := plain.Get(strings.Replace(origin, "https://", "http://", 1) + "/login"); err == nil {
		resp.Body.Close()
		if resp.StatusCode < 400 {
			t.Fatalf("plain HTTP to an HTTPS Hub answered %d", resp.StatusCode)
		}
	}
}

func TestPlainHTTPHubUsesAnInsecureCookieAndChecksOrigin(t *testing.T) {
	_, origin, start := startDirectHub(t, TLSHTTPPrivate)
	browser := directBrowser(t, nil)
	resp := createOwner(t, browser, origin, start.SetupCode)
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("setup status = %d", resp.StatusCode)
	}
	var names []string
	for _, c := range resp.Cookies() {
		names = append(names, c.Name)
		if c.Name == "muxd_session" && c.Secure {
			t.Fatal("plain HTTP cookie is Secure, so the browser would drop it")
		}
	}
	if strings.Join(names, ",") != "muxd_session" {
		t.Fatalf("cookies = %v", names)
	}
	home, err := browser.Get(origin + "/")
	if err != nil {
		t.Fatal(err)
	}
	home.Body.Close()
	if home.StatusCode != http.StatusOK {
		t.Fatalf("dashboard status = %d", home.StatusCode)
	}

	req, err := http.NewRequest(http.MethodPost, origin+"/logout", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", "http://evil.example:"+strconv.Itoa(80))
	cross, err := browser.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	cross.Body.Close()
	if cross.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-origin sign-out status = %d, want 403", cross.StatusCode)
	}
}
