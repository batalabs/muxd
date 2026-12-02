// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package roles

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/zalando/go-keyring"
)

func TestAccountCLIStoresCredentialAndRevokesOnLogout(t *testing.T) {
	profile := t.TempDir()
	t.Setenv("HOME", profile)
	t.Setenv("USERPROFILE", profile)
	keyring.MockInit()
	deviceCode := base64.RawURLEncoding.EncodeToString([]byte(strings.Repeat("d", 32)))
	secret := base64.RawURLEncoding.EncodeToString([]byte(strings.Repeat("s", 32)))
	var polls atomic.Int64
	var revoked atomic.Bool
	mux := http.NewServeMux()
	mux.HandleFunc("POST /auth/device/begin", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"device_code": deviceCode, "user_code": "ABCD23-EFGH45", "verification_uri": "https://" + r.Host + "/auth/device",
			"expires_in": 20, "interval": 1,
		})
	})
	mux.HandleFunc("POST /auth/device/poll", func(w http.ResponseWriter, r *http.Request) {
		var input map[string]string
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil || input["device_code"] != deviceCode {
			http.Error(w, "invalid code", http.StatusUnauthorized)
			return
		}
		if polls.Add(1) == 1 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"credential": secret})
	})
	mux.HandleFunc("POST /auth/device/logout", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+secret {
			http.Error(w, "invalid credential", http.StatusBadRequest)
			return
		}
		revoked.Store(true)
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /auth/device/status", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+secret || revoked.Load() {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	server := httptest.NewTLSServer(mux)
	defer server.Close()
	original := http.DefaultTransport
	http.DefaultTransport = server.Client().Transport
	t.Cleanup(func() { http.DefaultTransport = original })
	var out, stderr bytes.Buffer
	if code := RunAccountCLI("login", []string{"--headless", server.URL}, &out, &stderr); code != 0 {
		t.Fatalf("sign-in failed: %d %s", code, stderr.String())
	}
	if !strings.Contains(out.String(), "ABCD23-EFGH45") || strings.Contains(out.String(), secret) || strings.Contains(out.String(), deviceCode) {
		t.Fatal("CLI did not show the public code or leaked a private credential")
	}
	if saved, err := keyring.Get(cliKeyringService, server.URL); err != nil || saved != secret {
		t.Fatal("expected a saved OS credential")
	}
	if _, err := SetupTerminalHub(nil, strings.NewReader("localhost\n"), &out, &stderr); err != nil {
		t.Fatal(err)
	}
	if target, credential, err := ResolveTerminalHub(); err != nil || target != "localhost" || credential != "" {
		t.Fatal("the chosen localhost Hub did not take precedence over a saved account")
	}
	if _, err := SetupTerminalHub([]string{server.URL}, nil, &out, &stderr); err != nil {
		t.Fatal(err)
	}
	if target, credential, err := ResolveTerminalHub(); err != nil || target != server.URL || credential != secret {
		t.Fatal("the chosen HTTPS Hub did not reuse its sign-in")
	}
	for _, target := range []string{"", server.URL + "/"} {
		if remote, credential := SavedAccountRemote(target); remote != server.URL || credential != secret {
			t.Fatal("terminal did not resolve saved sign-in")
		}
	}
	for _, target := range []string{"https://unrelated.example", strings.Replace(server.URL, "https:", "http:", 1), server.URL + "/other"} {
		if remote, credential := SavedAccountRemote(target); remote != "" || credential != "" {
			t.Fatal("terminal resolved credentials for an unrelated origin")
		}
	}
	if code := RunAccountCLI("login", []string{"--headless", server.URL}, &out, &stderr); code != 0 || polls.Load() != 2 {
		t.Fatal("repeated sign-in failed to reuse an active device")
	}
	if code := RunAccountCLI("logout", nil, &out, &stderr); code != 0 || !revoked.Load() {
		t.Fatalf("logout failed: %d %s", code, stderr.String())
	}
	if _, err := keyring.Get(cliKeyringService, server.URL); err != keyring.ErrNotFound {
		t.Fatal("logout did not delete the credential")
	}
	if remote, credential := SavedAccountRemote(""); remote != "" || credential != "" {
		t.Fatal("logged-out Hub still active")
	}
	var opened string
	if err := loginHub(context.Background(), server.URL, hubTrustOptions{}, &out, &stderr, func(uri string) error {
		opened = uri
		return nil
	}); err != nil || opened != server.URL+"/auth/device" {
		t.Fatal("desktop sign-in did not launch the approved browser destination")
	}
}
