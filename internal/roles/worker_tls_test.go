// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package roles

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/batalabs/muxd/internal/hub"
	"github.com/batalabs/muxd/internal/hubtrust"
)

func TestJoinSavesTheWorkerCertificateTheHubIssues(t *testing.T) {
	isolateProfile(t)
	code := base64.RawURLEncoding.EncodeToString([]byte(strings.Repeat("i", 32)))
	credential := base64.RawURLEncoding.EncodeToString([]byte(strings.Repeat("w", 32)))
	workerID := "14dd2e81-93f5-4e5a-91ea-377098c8d2ab"
	var ca *hub.BuiltinCerts
	mux := http.NewServeMux()
	mux.HandleFunc("POST /auth/workers/enroll", func(w http.ResponseWriter, r *http.Request) {
		var input struct{ Code, Name, CSR string }
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil || input.Code != code || input.CSR == "" {
			http.Error(w, "missing request", http.StatusBadRequest)
			return
		}
		der, _ := base64.StdEncoding.DecodeString(input.CSR)
		csr, err := x509.ParseCertificateRequest(der)
		if err != nil {
			http.Error(w, "bad csr", http.StatusBadRequest)
			return
		}
		cert, err := ca.IssueWorkerCertificate(csr.PublicKey, "127.0.0.1")
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]string{"id": workerID, "credential": credential,
			"certificate": string(cert), "endpoint": "https://127.0.0.1:4196"})
	})
	server, certs := builtinHubServer(t, mux)
	ca = certs

	input, err := os.CreateTemp(t.TempDir(), "answers")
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
	if err := JoinWorker([]string{server.URL, "--fingerprint", hubtrust.Fingerprint(ca.CA())}, input, &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "https://127.0.0.1:4196") {
		t.Fatalf("join did not say where the worker serves HTTPS:\n%s", out.String())
	}
	saved, err := pairedWorker()
	if err != nil || saved == nil || saved.Endpoint != "https://127.0.0.1:4196" {
		t.Fatalf("enrollment = %+v, %v", saved, err)
	}
	dir, err := workerTLSDir()
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Join(dir, "key.pem"))
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("worker key mode = %v, %v", info.Mode().Perm(), err)
		}
	}
	cert, err := loadWorkerCert()
	if err != nil || cert == nil {
		t.Fatalf("loadWorkerCert = %v, %v", cert, err)
	}
	served, err := cert.GetCertificate(&tls.ClientHelloInfo{})
	if err != nil || served.Leaf.VerifyHostname("127.0.0.1") != nil {
		t.Fatalf("served certificate does not cover the endpoint: %v", err)
	}
	if cert.needsRenewal(time.Now()) {
		t.Fatal("a fresh certificate asks for renewal")
	}
	if !cert.needsRenewal(served.Leaf.NotAfter.Add(-24 * time.Hour)) {
		t.Fatal("a certificate a day from expiry does not ask for renewal")
	}
	if addr, err := workerTLSListen("https://127.0.0.1:4196"); err != nil || addr != "0.0.0.0:4196" {
		t.Fatalf("listen address = %q, %v", addr, err)
	}
	t.Setenv("MUXD_WORKER_LISTEN", "192.168.1.20:4196")
	if addr, _ := workerTLSListen("https://127.0.0.1:4196"); addr != "192.168.1.20:4196" {
		t.Fatalf("MUXD_WORKER_LISTEN ignored: %q", addr)
	}
	if err := ForgetWorker(); err != nil {
		t.Fatal(err)
	}
	if cert, err := loadWorkerCert(); err != nil || cert != nil {
		t.Fatal("forget kept the worker certificate")
	}
}
