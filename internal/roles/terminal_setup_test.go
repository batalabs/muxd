// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package roles

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/batalabs/muxd/internal/hub"
	"github.com/batalabs/muxd/internal/hubtrust"
	"github.com/zalando/go-keyring"
)

// deviceFlowHub serves an instantly approved terminal sign-in over HTTPS
// with a built-in Hub certificate.
func deviceFlowHub(t *testing.T) (string, *hub.BuiltinCerts, string) {
	t.Helper()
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
	return server.URL, certs, secret
}

func testSetup(input string, out *bytes.Buffer, configured *bool) terminalSetup {
	return terminalSetup{
		in: bufio.NewReader(strings.NewReader(input)), out: out, stderr: out,
		configureModels: func() error { *configured = true; return nil },
		needsModel:      func() bool { return true },
	}
}

func TestFirstRunWizard(t *testing.T) {
	t.Run("on this computer only sets up a model in the terminal", func(t *testing.T) {
		isolateProfile(t)
		var out bytes.Buffer
		var configured bool
		target, err := testSetup("1\n", &out, &configured).run(nil)
		if err != nil || target != localhostHub || !configured {
			t.Fatalf("target %q, configured %v, err %v\n%s", target, configured, err, out.String())
		}
		if saved, _ := TerminalHub(); saved != localhostHub {
			t.Fatalf("saved Hub = %q", saved)
		}
		if !strings.Contains(out.String(), "Connect to a Hub") {
			t.Fatalf("the wizard did not offer both choices:\n%s", out.String())
		}
	})

	t.Run("connect by address confirms the fingerprint and signs in", func(t *testing.T) {
		isolateProfile(t)
		origin, certs, secret := deviceFlowHub(t)
		var out bytes.Buffer
		var configured bool
		target, err := testSetup("2\n"+origin+"\ny\n", &out, &configured).run(nil)
		if err != nil || target != origin || configured {
			t.Fatalf("target %q, configured %v, err %v\n%s", target, configured, err, out.String())
		}
		if !strings.Contains(out.String(), hubtrust.Fingerprint(certs.CA())) {
			t.Fatal("the wizard did not show the fingerprint to compare")
		}
		if saved, _ := keyring.Get(cliKeyringService, origin); saved != secret {
			t.Fatal("the wizard did not sign in")
		}
	})

	t.Run("connect by code pins without asking", func(t *testing.T) {
		isolateProfile(t)
		origin, certs, _ := deviceFlowHub(t)
		code := hubtrust.EncodeConnectCode(origin, hubtrust.Fingerprint(certs.CA()))
		var out bytes.Buffer
		var configured bool
		target, err := testSetup("2\n"+code+"\n", &out, &configured).run(nil)
		if err != nil || target != origin {
			t.Fatalf("target %q, err %v\n%s", target, err, out.String())
		}
		if strings.Contains(out.String(), "[y/N]") {
			t.Fatal("a connect code with a fingerprint still asked for confirmation")
		}
		if pinned, found, _ := (hubtrust.Store{}).Get(origin); !found || !pinned.Equal(certs.CA()) {
			t.Fatal("the code's certificate was not pinned")
		}
	})
}

func TestSetupWithAConnectCode(t *testing.T) {
	t.Run("muxd setup <code> works without a terminal", func(t *testing.T) {
		isolateProfile(t)
		origin, certs, _ := deviceFlowHub(t)
		code := hubtrust.EncodeConnectCode(origin, hubtrust.Fingerprint(certs.CA()))
		var out bytes.Buffer
		target, err := SetupTerminalHub([]string{code}, nil, &out, &out)
		if err != nil || target != origin {
			t.Fatalf("target %q, err %v\n%s", target, err, out.String())
		}
	})

	t.Run("a code for another certificate is refused", func(t *testing.T) {
		isolateProfile(t)
		origin, _, _ := deviceFlowHub(t)
		other, err := hub.OpenBuiltinCerts(filepath.Join(t.TempDir(), "other"), []string{"127.0.0.1"})
		if err != nil {
			t.Fatal(err)
		}
		code := hubtrust.EncodeConnectCode(origin, hubtrust.Fingerprint(other.CA()))
		var out bytes.Buffer
		_, err = SetupTerminalHub([]string{code}, strings.NewReader("y\n"), &out, &out)
		if err == nil || !strings.Contains(err.Error(), "not the fingerprint") {
			t.Fatalf("error = %v", err)
		}
		if _, found, _ := (hubtrust.Store{}).Get(origin); found {
			t.Fatal("a mismatched certificate was pinned")
		}
	})

	t.Run("a mistyped code fails clearly", func(t *testing.T) {
		isolateProfile(t)
		code := hubtrust.EncodeConnectCode("https://192.168.1.10:4097", "")
		bad := code[:len(code)-2] + "zz"
		var out bytes.Buffer
		if _, err := SetupTerminalHub([]string{bad}, nil, &out, &out); err == nil || !strings.Contains(err.Error(), "connect code") {
			t.Fatalf("error = %v", err)
		}
	})
}
