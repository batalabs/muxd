// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/batalabs/muxd/internal/hubtrust"
)

func newCSR(t *testing.T) (*ecdsa.PrivateKey, string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{}, key)
	if err != nil {
		t.Fatal(err)
	}
	return key, base64.StdEncoding.EncodeToString(der)
}

func enrollWithCSR(t *testing.T, client *http.Client, origin, code, csr string) (int, map[string]string) {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"code": code, "name": "laptop", "csr": csr})
	resp, err := client.Post(origin+"/auth/workers/enroll", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]string
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func TestPairingIssuesAWorkerCertificateTheHubTrusts(t *testing.T) {
	h, origin, _ := startDirectHub(t, TLSBuiltin)
	ca := h.network.Certs.(*BuiltinCerts).CA()
	invite, err := issueWorkerInvitation(context.Background(), h.db, "https://127.0.0.1:4096", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: hubtrust.TransportFor(origin, ca), Timeout: 10 * time.Second}
	key, csr := newCSR(t)
	status, out := enrollWithCSR(t, client, origin, invite.secret, csr)
	if status != http.StatusCreated || out["certificate"] == "" || out["endpoint"] != "https://127.0.0.1:4096" {
		t.Fatalf("enroll status = %d, response keys %v", status, keys(out))
	}

	var chain [][]byte
	rest := []byte(out["certificate"])
	for {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			break
		}
		chain = append(chain, block.Bytes)
	}
	leaf, err := x509.ParseCertificate(chain[0])
	if err != nil {
		t.Fatal(err)
	}
	if !publicKeysMatch(leaf.PublicKey, &key.PublicKey) {
		t.Fatal("the certificate is not for the worker's own key")
	}
	if err := leaf.VerifyHostname("127.0.0.1"); err != nil {
		t.Fatalf("certificate does not cover the approved endpoint: %v", err)
	}

	worker := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	worker.Listener = tls.NewListener(worker.Listener, &tls.Config{Certificates: []tls.Certificate{{Certificate: chain, PrivateKey: key}}})
	worker.Start()
	t.Cleanup(worker.Close)
	resp, err := h.workerClient(5 * time.Second).Get(strings.Replace(worker.URL, "http://", "https://", 1))
	if err != nil {
		t.Fatalf("the Hub does not trust the certificate it issued: %v", err)
	}
	resp.Body.Close()

	t.Run("the worker renews with its own credential", func(t *testing.T) {
		_, csr := newCSR(t)
		body, _ := json.Marshal(map[string]string{"csr": csr})
		req, _ := http.NewRequest(http.MethodPost, origin+"/api/worker/"+out["id"]+"/certificate", bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+out["credential"])
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var renewed map[string]string
		_ = json.NewDecoder(resp.Body).Decode(&renewed)
		if resp.StatusCode != http.StatusOK || !strings.Contains(renewed["certificate"], "CERTIFICATE") {
			t.Fatalf("renew status = %d", resp.StatusCode)
		}
		anon, _ := http.NewRequest(http.MethodPost, origin+"/api/worker/"+out["id"]+"/certificate", bytes.NewReader(body))
		resp, err = client.Do(anon)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("renewal without a credential = %d", resp.StatusCode)
		}
	})
}

func TestPairingWithoutBuiltinCAIssuesNoCertificate(t *testing.T) {
	f := newPasswordHub(t)
	invite, err := issueWorkerInvitation(context.Background(), f.db, "https://worker.example", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	_, csr := newCSR(t)
	status, out := enrollWithCSR(t, f.server.Client(), f.origin, invite.secret, csr)
	if status != http.StatusCreated || out["certificate"] != "" {
		t.Fatalf("status = %d, certificate issued = %v", status, out["certificate"] != "")
	}
}

func TestPairingRefusesABadCSR(t *testing.T) {
	h, origin, _ := startDirectHub(t, TLSBuiltin)
	invite, err := issueWorkerInvitation(context.Background(), h.db, "https://127.0.0.1:4096", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: hubtrust.TransportFor(origin, h.network.Certs.(*BuiltinCerts).CA()), Timeout: 10 * time.Second}
	status, _ := enrollWithCSR(t, client, origin, invite.secret, base64.StdEncoding.EncodeToString([]byte("not a csr")))
	if status != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 before the code is used", status)
	}
	_, csr := newCSR(t)
	if status, _ := enrollWithCSR(t, client, origin, invite.secret, csr); status != http.StatusCreated {
		t.Fatalf("the code was spent by the refused request: %d", status)
	}
}

func keys(m map[string]string) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}
