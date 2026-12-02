// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package daemon

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/batalabs/muxd/internal/netutil"
)

func TestClientConnectionQRCode(t *testing.T) {
	isolateQRProfile(t)
	srv, _ := newTestServer(t)
	srv.port = 4096
	if err := WriteLockfile(srv.port, srv.AuthToken(), srv.BindAddress()); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	srv.registerRoutes(mux)
	httpServer := httptest.NewServer(mux)
	defer httpServer.Close()
	client := NewDaemonClient(0)
	client.SetBaseURL(httpServer.URL)
	original := srv.AuthToken()
	client.SetAuthToken(original)

	qr, err := client.ConnectionQRCode(true)
	if err != nil {
		t.Fatal(err)
	}
	next := client.AuthToken()
	if next == "" || next == original || next != srv.AuthToken() {
		t.Fatal("client and daemon must adopt a fresh matching token")
	}
	lf, err := ReadLockfile()
	if err != nil || lf.Token != next {
		t.Fatal("lockfile must carry the rotated token")
	}
	want, err := netutil.GenerateQRCodeASCII("localhost", srv.port, next)
	if err != nil || qr != want {
		t.Fatal("QR should contain the daemon's advertised endpoint and refreshed token")
	}
	client.SetAuthToken(original)
	if _, err := client.ConnectionQRCode(false); err == nil {
		t.Fatal("the prior token must not authorize a QR")
	}
}

func TestClientConnectionQRCodeRefusesIncompatibleOrigins(t *testing.T) {
	calls := 0
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer s.Close()
	for _, origin := range []string{s.URL, s.URL + "/api/hub/proxy/node", "http://127.0.0.1:1/api/hub/proxy/node"} {
		c := NewDaemonClient(0)
		c.httpClient = s.Client()
		c.SetBaseURL(origin)
		c.SetAuthToken("original")
		if _, err := c.ConnectionQRCode(true); err == nil || c.AuthToken() != "original" {
			t.Fatal("an unsupported origin must be rejected before rotating a token")
		}
	}
	if calls != 0 {
		t.Fatal("unsupported origins received a pairing request")
	}
}

func isolateQRProfile(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	t.Setenv("APPDATA", dir)
	t.Setenv("LOCALAPPDATA", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
}
