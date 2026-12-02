// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package roles

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/batalabs/muxd/internal/config"
	"github.com/zalando/go-keyring"
)

// withoutKeyring isolates the profile and makes every OS keyring call fail
// the way a host without a Secret Service does.
func withoutKeyring(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	for _, key := range []string{"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA"} {
		t.Setenv(key, home)
	}
	keyring.MockInitWithError(errors.New("no secret service"))
	t.Cleanup(keyring.MockInit)
	path, err := credentialFilePath()
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func requirePrivateFile(t *testing.T, path string) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("%s has mode %o, want 600", path, info.Mode().Perm())
	}
}

func TestCredentialFallback(t *testing.T) {
	t.Run("saves to a private file when the keyring is unavailable", func(t *testing.T) {
		path := withoutKeyring(t)
		var notice bytes.Buffer
		if err := setCredential("svc", "user", "secret-value", &notice); err != nil {
			t.Fatal(err)
		}
		if line := notice.String(); !strings.Contains(line, "unavailable") || !strings.Contains(line, path) || strings.Count(line, "\n") != 1 {
			t.Errorf("notice = %q, want one line naming %s", line, path)
		}
		if strings.Contains(notice.String(), "secret-value") {
			t.Error("notice exposed the credential")
		}
		requirePrivateFile(t, path)
		if got, err := getCredential("svc", "user"); err != nil || got != "secret-value" {
			t.Fatalf("getCredential() = %q, %v", got, err)
		}
	})

	t.Run("restricts an existing file to the owner", func(t *testing.T) {
		path := withoutKeyring(t)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(`{"other":{"user":"kept"}}`), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := setCredential("svc", "user", "secret-value", nil); err != nil {
			t.Fatal(err)
		}
		requirePrivateFile(t, path)
		if got, err := getCredential("other", "user"); err != nil || got != "kept" {
			t.Fatalf("an unrelated credential was lost: %q, %v", got, err)
		}
	})

	t.Run("delete removes the file and reports not found afterwards", func(t *testing.T) {
		path := withoutKeyring(t)
		if err := setCredential("svc", "user", "secret-value", nil); err != nil {
			t.Fatal(err)
		}
		if err := deleteCredential("svc", "user"); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("credential file still exists: %v", err)
		}
		if _, err := getCredential("svc", "user"); !errors.Is(err, keyring.ErrNotFound) {
			t.Fatalf("getCredential() error = %v, want ErrNotFound", err)
		}
		if err := deleteCredential("svc", "user"); err != nil {
			t.Fatalf("deleting a missing credential: %v", err)
		}
	})

	t.Run("uses the keyring when it is available", func(t *testing.T) {
		path := withoutKeyring(t)
		keyring.MockInit()
		var notice bytes.Buffer
		if err := setCredential("svc", "user", "secret-value", &notice); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) || notice.Len() != 0 {
			t.Fatalf("wrote a fallback file (%v) or notice %q with a working keyring", err, notice.String())
		}
		if got, err := keyring.Get("svc", "user"); err != nil || got != "secret-value" {
			t.Fatalf("keyring.Get() = %q, %v", got, err)
		}
	})

	t.Run("still reads a file credential once the keyring works", func(t *testing.T) {
		withoutKeyring(t)
		if err := setCredential("svc", "user", "secret-value", nil); err != nil {
			t.Fatal(err)
		}
		keyring.MockInit()
		if got, err := getCredential("svc", "user"); err != nil || got != "secret-value" {
			t.Fatalf("getCredential() = %q, %v", got, err)
		}
		if err := deleteCredential("svc", "user"); err != nil {
			t.Fatal(err)
		}
		if _, err := getCredential("svc", "user"); !errors.Is(err, keyring.ErrNotFound) {
			t.Fatalf("getCredential() error = %v, want ErrNotFound", err)
		}
	})
}

func TestWorkerEnrollmentWithoutKeyring(t *testing.T) {
	path := withoutKeyring(t)
	if worker, err := pairedWorker(); err != nil || worker != nil {
		t.Fatalf("an unpaired worker without a keyring = %v, %v; want a local-only worker", worker, err)
	}
	code := base64.RawURLEncoding.EncodeToString([]byte(strings.Repeat("i", 32)))
	credential := base64.RawURLEncoding.EncodeToString([]byte(strings.Repeat("w", 32)))
	workerID := "14dd2e81-93f5-4e5a-91ea-377098c8d2ab"
	mux := http.NewServeMux()
	mux.HandleFunc("POST /auth/workers/enroll", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]string{"id": workerID, "credential": credential})
	})
	server := httptest.NewTLSServer(mux)
	defer server.Close()
	original := http.DefaultTransport
	http.DefaultTransport = server.Client().Transport
	t.Cleanup(func() { http.DefaultTransport = original })
	input, err := os.CreateTemp(t.TempDir(), "pairing")
	if err != nil {
		t.Fatal(err)
	}
	defer input.Close()
	if _, err := input.WriteString(code + "\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := input.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := JoinWorker([]string{server.URL}, input, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), path) || strings.Contains(out.String(), credential) {
		t.Fatalf("join output %q should name %s without the credential", out.String(), path)
	}
	requirePrivateFile(t, path)
	saved, err := pairedWorker()
	if err != nil || saved == nil || saved.ID != workerID || saved.Credential != credential {
		t.Fatalf("pairedWorker() = %+v, %v", saved, err)
	}
	if err := ForgetWorker(); err != nil {
		t.Fatal(err)
	}
	if saved, err := pairedWorker(); err != nil || saved != nil {
		t.Fatalf("forget left the enrollment behind: %+v, %v", saved, err)
	}
}

func TestTerminalSignInWithoutKeyring(t *testing.T) {
	path := withoutKeyring(t)
	origin := "https://hub.example"
	secret := base64.RawURLEncoding.EncodeToString([]byte(strings.Repeat("s", 32)))
	var stderr bytes.Buffer
	if err := setCredential(cliKeyringService, origin, secret, &stderr); err != nil {
		t.Fatal(err)
	}
	if err := setCredential(cliKeyringService, "active", origin, nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stderr.String(), path) {
		t.Errorf("notice %q does not name %s", stderr.String(), path)
	}
	if remote, credential := SavedAccountRemote(""); remote != origin || credential != secret {
		t.Fatalf("SavedAccountRemote() = %q, %q", remote, credential)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var saved map[string]map[string]string
	if err := json.Unmarshal(raw, &saved); err != nil || saved[cliKeyringService][origin] != secret {
		t.Fatalf("credential file = %s, %v", raw, err)
	}
	if dir := filepath.Dir(path); dir != config.ConfigDir() {
		t.Errorf("credential file is in %s, want the muxd config dir %s", dir, config.ConfigDir())
	}
}
