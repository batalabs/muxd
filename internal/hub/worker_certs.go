// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"crypto"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"net/url"
)

// maxWorkerCSR bounds a base64 certificate request. An ECDSA or RSA-4096
// request is well under this.
const maxWorkerCSR = 4096

// IssueWorkerCertificate signs a server certificate for a worker's approved
// HTTPS host with the Hub's CA, for the worker's own key. It returns the
// certificate and the CA, PEM encoded. The worker's key never leaves it.
func (b *BuiltinCerts) IssueWorkerCertificate(pub crypto.PublicKey, host string) ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	der, err := b.sign(pub, []string{host}, host, builtinServerLifetime)
	if err != nil {
		return nil, err
	}
	return append(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: b.ca.Raw})...), nil
}

// parseWorkerCSR decodes a base64 DER certificate request and checks that
// the worker holds its key.
func parseWorkerCSR(raw string) (*x509.CertificateRequest, error) {
	if len(raw) > maxWorkerCSR {
		return nil, errors.New("certificate request too large")
	}
	der, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		return nil, err
	}
	csr, err := x509.ParseCertificateRequest(der)
	if err != nil {
		return nil, err
	}
	if err := csr.CheckSignature(); err != nil {
		return nil, err
	}
	return csr, nil
}

// workerCertificate issues a certificate for the worker's approved endpoint
// when this Hub runs its built-in CA. It returns nil, nil otherwise: such a
// worker keeps using its own HTTPS setup.
func (h *Hub) workerCertificate(csr *x509.CertificateRequest, endpoint string) ([]byte, error) {
	certs, ok := h.network.Certs.(*BuiltinCerts)
	if !ok || csr == nil {
		return nil, nil
	}
	target, err := url.Parse(endpoint)
	if err != nil || target.Scheme != "https" || target.Hostname() == "" {
		return nil, nil
	}
	return certs.IssueWorkerCertificate(csr.PublicKey, target.Hostname())
}

// renewWorkerCertificate issues a fresh certificate for the calling worker's
// approved endpoint. Workers call it before theirs expires.
func (h *Hub) renewWorkerCertificate(w http.ResponseWriter, r *http.Request) {
	if !h.accountRoute(w, r) {
		return
	}
	var input struct{ CSR string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2*maxWorkerCSR)).Decode(&input); err != nil {
		http.Error(w, "Invalid certificate request", http.StatusBadRequest)
		return
	}
	csr, err := parseWorkerCSR(input.CSR)
	if err != nil {
		http.Error(w, "Invalid certificate request", http.StatusBadRequest)
		return
	}
	h.scopedWorkerOperation(w, r, func(device hubDevice) {
		var endpoint string
		if err := h.db.QueryRowContext(r.Context(), "SELECT endpoint FROM hub_auth_workers WHERE id = ?", device.workerID).Scan(&endpoint); err != nil {
			http.Error(w, "Worker identity unavailable", http.StatusServiceUnavailable)
			return
		}
		cert, err := h.workerCertificate(csr, endpoint)
		if err != nil {
			http.Error(w, "Could not issue a certificate", http.StatusServiceUnavailable)
			return
		}
		if cert == nil {
			http.Error(w, "This Hub does not issue worker certificates", http.StatusConflict)
			return
		}
		writeHubJSON(w, http.StatusOK, map[string]string{"certificate": string(cert)})
	})
}
