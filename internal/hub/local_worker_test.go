// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/batalabs/muxd/internal/hubtrust"
)

func registerLocal(t *testing.T, base, credential string, port int) *http.Response {
	t.Helper()
	client := NewEnrolledNodeClient(base, credential, "worker-token")
	body := strings.NewReader(`{"name":"box","host":"127.0.0.1","port":` + strconv.Itoa(port) + `,"token":"worker-token","version":"test","workspace":"/srv/proj"}`)
	req, err := http.NewRequest(http.MethodPost, base+"/api/worker/register", body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+credential)
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp
}

func TestLocalWorkerRegistersOverLoopback(t *testing.T) {
	h, origin, _ := startDirectHub(t, TLSBuiltin)
	worker, err := h.EnableLocalWorker(context.Background(), "box")
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(worker.URL)
	if err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" {
		t.Fatalf("local worker Hub URL = %q, want http://127.0.0.1:<port>", worker.URL)
	}

	t.Run("its credential registers through the loopback listener", func(t *testing.T) {
		if resp := registerLocal(t, worker.URL, worker.Credential, 4555); resp.StatusCode != http.StatusCreated {
			t.Fatalf("register status = %d", resp.StatusCode)
		}
		node := h.getNode(worker.ID)
		if node == nil || node.Endpoint != "http://127.0.0.1:4555" {
			t.Fatalf("node = %+v", node)
		}
		if target, err := h.workerTarget(node); err != nil || target.String() != "http://127.0.0.1:4555" {
			t.Fatalf("workerTarget = %v, %v", target, err)
		}
	})

	t.Run("the same credential is refused on the public listener", func(t *testing.T) {
		ca := h.network.Certs.(*BuiltinCerts).CA()
		client := &http.Client{Transport: hubtrust.TransportFor(origin, ca), Timeout: 5 * time.Second}
		req, err := http.NewRequest(http.MethodPost, origin+"/api/worker/register",
			strings.NewReader(`{"name":"box","port":4555,"token":"worker-token"}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+worker.Credential)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("public register status = %d, want 403", resp.StatusCode)
		}
	})

	t.Run("the loopback listener serves only worker routes", func(t *testing.T) {
		resp, err := http.Get(worker.URL + "/login")
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("GET /login on the worker listener = %d, want 404", resp.StatusCode)
		}
	})

	t.Run("it shows in Worker access", func(t *testing.T) {
		h.plainPages = true // this test reads the server-rendered page
		rec := httptest.NewRecorder()
		h.workerAccess(rec, httptest.NewRequest(http.MethodGet, "/access/workers", nil))
		if !strings.Contains(rec.Body.String(), "box") || !strings.Contains(rec.Body.String(), "this computer") {
			t.Fatalf("Worker access does not list the same-machine worker:\n%s", rec.Body.String())
		}
	})

	t.Run("a restart keeps the worker and replaces its credential", func(t *testing.T) {
		again, err := h.EnableLocalWorker(context.Background(), "box")
		if err != nil {
			t.Fatal(err)
		}
		if again.ID != worker.ID || again.Credential == worker.Credential {
			t.Fatalf("restart gave worker %s, want the same ID with a new credential", again.ID)
		}
		if resp := registerLocal(t, again.URL, worker.Credential, 4556); resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("the old credential still registers: %d", resp.StatusCode)
		}
	})
}

func TestWorkerTargetAllowsPlainHTTPOnlyForTheLocalWorker(t *testing.T) {
	h := NewHub(openIdentityTestDB(t), nil, nil, "")
	h.localWorkerID = "local-id"
	tests := []struct {
		name string
		node Node
		ok   bool
	}{
		{"remote HTTPS worker", Node{ID: "remote", Endpoint: "https://worker.example"}, true},
		{"remote plain HTTP worker", Node{ID: "remote", Endpoint: "http://192.168.1.20:4096"}, false},
		{"remote worker claiming loopback", Node{ID: "remote", Endpoint: "http://127.0.0.1:4096"}, false},
		{"local worker on loopback", Node{ID: "local-id", Endpoint: "http://127.0.0.1:4096"}, true},
		{"local worker on a LAN address", Node{ID: "local-id", Endpoint: "http://192.168.1.20:4096"}, false},
		{"local worker on localhost name", Node{ID: "local-id", Endpoint: "http://localhost:4096"}, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := h.workerTarget(&tc.node)
			if (err == nil) != tc.ok {
				t.Fatalf("workerTarget error = %v, want ok=%v", err, tc.ok)
			}
		})
	}
}

func TestPairingRefusesAPlainHTTPWorker(t *testing.T) {
	f := newPasswordHub(t)
	owner := f.setupOwner()
	page := f.post(owner, "/access/workers/invite", url.Values{"endpoint": {"http://192.168.1.20:4096"}})
	if page.status != http.StatusBadRequest {
		t.Fatalf("plain HTTP pairing status = %d, want 400", page.status)
	}
}
