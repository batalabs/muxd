// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package roles

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/batalabs/muxd/internal/hub"
	"github.com/batalabs/muxd/internal/hubtrust"
	"github.com/zalando/go-keyring"
)

// builtinHubServer serves handler over HTTPS with a certificate from a new
// built-in Hub CA, as muxd hub does in builtin TLS mode.
func builtinHubServer(t *testing.T, handler http.Handler) (*httptest.Server, *hub.BuiltinCerts) {
	t.Helper()
	certs, err := hub.OpenBuiltinCerts(filepath.Join(t.TempDir(), "hub-tls"), []string{"127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	// Serve through the Hub's own TLS configuration: httptest.StartTLS would
	// add its default certificate, which wins for clients that send no SNI.
	server := httptest.NewUnstartedServer(handler)
	server.Listener = tls.NewListener(server.Listener, certs.TLSConfig())
	server.Start()
	server.URL = strings.Replace(server.URL, "http://", "https://", 1)
	t.Cleanup(server.Close)
	return server, certs
}

func isolateProfile(t *testing.T) {
	t.Helper()
	profile := t.TempDir()
	for _, key := range []string{"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA"} {
		t.Setenv(key, profile)
	}
	keyring.MockInit()
	// Any sign-in that opens a browser runs this test binary instead (see TestMain).
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("BROWSER", executable)
	t.Setenv("MUXD_TEST_BROWSER_OUT", filepath.Join(profile, "browser-opened"))
}

func TestConfirmHubCertificate(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })

	t.Run("the user confirms the fingerprint on first use", func(t *testing.T) {
		isolateProfile(t)
		server, certs := builtinHubServer(t, ok)
		var out bytes.Buffer
		err := confirmHubCertificate(context.Background(), server.URL, hubTrustOptions{in: strings.NewReader("y\n")}, &out)
		if err != nil {
			t.Fatal(err)
		}
		fingerprint := hubtrust.Fingerprint(certs.CA())
		if !strings.Contains(out.String(), fingerprint) || !strings.Contains(out.String(), server.URL) {
			t.Fatalf("prompt did not show the Hub address and fingerprint:\n%s", out.String())
		}
		pinned, found, err := hubtrust.Store{}.Get(server.URL)
		if err != nil || !found || !pinned.Equal(certs.CA()) {
			t.Fatalf("pin not saved: found=%v err=%v", found, err)
		}
		client := &http.Client{Transport: hubtrust.Transport(server.URL)}
		resp, err := client.Get(server.URL)
		if err != nil {
			t.Fatalf("pinned connection failed: %v", err)
		}
		resp.Body.Close()
	})

	t.Run("the user refuses", func(t *testing.T) {
		isolateProfile(t)
		server, _ := builtinHubServer(t, ok)
		var out bytes.Buffer
		err := confirmHubCertificate(context.Background(), server.URL, hubTrustOptions{in: strings.NewReader("n\n")}, &out)
		if err == nil || !strings.Contains(err.Error(), "not confirmed") {
			t.Fatalf("error = %v", err)
		}
		if _, found, _ := (hubtrust.Store{}).Get(server.URL); found {
			t.Fatal("a refused certificate was pinned")
		}
	})

	t.Run("--fingerprint pins without a prompt", func(t *testing.T) {
		isolateProfile(t)
		server, certs := builtinHubServer(t, ok)
		fingerprint := strings.ToLower(strings.ReplaceAll(hubtrust.Fingerprint(certs.CA()), ":", ""))
		var out bytes.Buffer
		if err := confirmHubCertificate(context.Background(), server.URL, hubTrustOptions{fingerprint: fingerprint}, &out); err != nil {
			t.Fatal(err)
		}
		if _, found, _ := (hubtrust.Store{}).Get(server.URL); !found {
			t.Fatal("--fingerprint did not pin")
		}
	})

	t.Run("a wrong --fingerprint is refused", func(t *testing.T) {
		isolateProfile(t)
		server, certs := builtinHubServer(t, ok)
		wrong := strings.Repeat("AB:", 31) + "AB"
		var out bytes.Buffer
		err := confirmHubCertificate(context.Background(), server.URL, hubTrustOptions{fingerprint: wrong}, &out)
		if err == nil || !strings.Contains(err.Error(), hubtrust.Fingerprint(certs.CA())) {
			t.Fatalf("error = %v, want one showing what the Hub presented", err)
		}
		if _, found, _ := (hubtrust.Store{}).Get(server.URL); found {
			t.Fatal("a mismatched certificate was pinned")
		}
	})

	t.Run("a changed certificate is refused without asking", func(t *testing.T) {
		isolateProfile(t)
		server, _ := builtinHubServer(t, ok)
		other, err := hub.OpenBuiltinCerts(filepath.Join(t.TempDir(), "other"), []string{"127.0.0.1"})
		if err != nil {
			t.Fatal(err)
		}
		if err := (hubtrust.Store{}).Save(server.URL, other.CA()); err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		err = confirmHubCertificate(context.Background(), server.URL, hubTrustOptions{in: strings.NewReader("y\n")}, &out)
		if err == nil || !strings.Contains(err.Error(), "changed") || !strings.Contains(err.Error(), "--fingerprint") {
			t.Fatalf("error = %v, want a refusal that explains how to re-pin", err)
		}
		pinned, _, _ := hubtrust.Store{}.Get(server.URL)
		if !pinned.Equal(other.CA()) {
			t.Fatal("a changed certificate replaced the pin silently")
		}

		var again bytes.Buffer
		if err := confirmHubCertificate(context.Background(), server.URL, hubTrustOptions{in: strings.NewReader("y\n"), repin: true}, &again); err != nil {
			t.Fatalf("--repin with confirmation: %v", err)
		}
	})
}

func TestLoginThroughAPinnedHub(t *testing.T) {
	isolateProfile(t)
	deviceCode := base64.RawURLEncoding.EncodeToString([]byte(strings.Repeat("d", 32)))
	secret := base64.RawURLEncoding.EncodeToString([]byte(strings.Repeat("s", 32)))
	mux := http.NewServeMux()
	mux.HandleFunc("POST /auth/device/begin", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"device_code": deviceCode, "user_code": "ABCD23-EFGH45", "verification_uri": "https://" + r.Host + "/auth/device",
			"expires_in": 20, "interval": 1,
		})
	})
	mux.HandleFunc("POST /auth/device/poll", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"credential": secret})
	})
	server, certs := builtinHubServer(t, mux)
	var out, stderr bytes.Buffer
	args := []string{"--headless", "--fingerprint", hubtrust.Fingerprint(certs.CA()), server.URL}
	if code := RunAccountCLI("login", args, &out, &stderr); code != 0 {
		t.Fatalf("login failed: %d %s", code, stderr.String())
	}
	if saved, err := keyring.Get(cliKeyringService, server.URL); err != nil || saved != secret {
		t.Fatal("login through the pinned Hub did not save the sign-in")
	}
}
