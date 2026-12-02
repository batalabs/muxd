// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package roles

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/zalando/go-keyring"

	"github.com/batalabs/muxd/internal/config"
	"github.com/batalabs/muxd/internal/daemon"
)

func TestWorkerJoinStoresEnrollmentAndHidesPairingSecrets(t *testing.T) {
	keyring.MockInit()
	code := base64.RawURLEncoding.EncodeToString([]byte(strings.Repeat("i", 32)))
	credential := base64.RawURLEncoding.EncodeToString([]byte(strings.Repeat("w", 32)))
	workerID := "14dd2e81-93f5-4e5a-91ea-377098c8d2ab"
	mux := http.NewServeMux()
	mux.HandleFunc("POST /auth/workers/enroll", func(w http.ResponseWriter, r *http.Request) {
		var input struct{ Code, Name string }
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil || input.Code != code || input.Name == "" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]string{"id": workerID, "credential": credential})
	})
	server := httptest.NewTLSServer(mux)
	defer server.Close()
	originalTransport := http.DefaultTransport
	http.DefaultTransport = server.Client().Transport
	t.Cleanup(func() { http.DefaultTransport = originalTransport })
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
	if strings.Contains(out.String(), code) || strings.Contains(out.String(), credential) {
		t.Fatal("worker enrollment exposed a secret")
	}
	saved, err := pairedWorker()
	if err != nil || saved == nil || saved.Origin != server.URL || saved.ID != workerID || saved.Credential != credential {
		t.Fatal("worker enrollment was not preserved in the credential store")
	}
	if err := JoinWorker([]string{server.URL}, input, &out); err == nil {
		t.Fatal("second pairing overwrote an existing worker")
	}
	if err := ForgetWorker(); err != nil {
		t.Fatal(err)
	}
	if saved, err := pairedWorker(); err != nil || saved != nil {
		t.Fatal("forget did not remove saved pairing")
	}
}

func TestHubRegistrationToken(t *testing.T) {
	tests := []struct {
		name     string
		enrolled bool
		wantSame bool
	}{
		{name: "the built-in Hub uses the worker token", enrolled: false, wantSame: true},
		{name: "a shared Hub gets its own token", enrolled: true, wantSame: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			prefs := config.DefaultPreferences()
			srv := daemon.NewServer(nil, "", "", "", nil, &prefs)
			got := hubRegistrationToken(srv, tc.enrolled)
			if got == "" || (got == srv.AuthToken()) != tc.wantSame {
				t.Fatalf("token %q, worker token %q, want same=%v", got, srv.AuthToken(), tc.wantSame)
			}
		})
	}
}
