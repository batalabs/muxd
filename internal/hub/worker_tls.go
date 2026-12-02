// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"net/url"
	"time"

	"github.com/batalabs/muxd/internal/hubtrust"
)

// workerTarget returns the URL the Hub uses to reach an enrolled worker. Only
// HTTPS is accepted, except for the worker this Hub runs in its own process,
// which it reaches over plain HTTP on 127.0.0.1. That worker's endpoint can
// only be set by a registration on the Hub's loopback listener.
func (h *Hub) workerTarget(node *Node) (*url.URL, error) {
	if target, err := secureOIDCURL(node.Endpoint); err == nil {
		return target, nil
	}
	target, err := url.Parse(node.Endpoint)
	if err != nil || target.Scheme != "http" || target.User != nil || target.RawQuery != "" || target.Fragment != "" {
		return nil, errors.New("worker endpoint must be HTTPS")
	}
	h.mu.RLock()
	local := h.localWorkerID
	h.mu.RUnlock()
	ip := net.ParseIP(target.Hostname())
	if local == "" || node.ID != local || ip == nil || !ip.IsLoopback() {
		return nil, errors.New("worker endpoint must be HTTPS unless it is this Hub's own worker on loopback")
	}
	return target, nil
}

// workerTransport is how the Hub connects to workers: the system's trusted
// roots, plus the Hub's own CA in built-in TLS mode, which issues
// certificates to workers when they pair.
func (h *Hub) workerTransport() http.RoundTripper {
	h.mu.RLock()
	transport := h.toWorkers
	h.mu.RUnlock()
	if transport != nil {
		return transport
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.toWorkers == nil {
		base := http.DefaultTransport.(*http.Transport).Clone()
		if ca := h.builtinCA(); ca != nil {
			roots, err := x509.SystemCertPool()
			if err != nil || roots == nil {
				roots = x509.NewCertPool()
			}
			roots.AddCert(ca)
			base.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots}
		}
		h.toWorkers = base
	}
	return h.toWorkers
}

func (h *Hub) builtinCA() *x509.Certificate {
	if certs, ok := h.network.Certs.(*BuiltinCerts); ok {
		return certs.CA()
	}
	return nil
}

// workerClient returns an HTTP client for requests to workers. It never
// follows redirects, so a worker cannot send the Hub's credentials elsewhere.
func (h *Hub) workerClient(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout, Transport: h.workerTransport(), CheckRedirect: noHubRedirect}
}

// workerHubURL accepts the Hub address a worker calls: HTTPS, or plain HTTP
// on a loopback IP, which is how the Hub reaches the worker it runs itself.
func workerHubURL(origin string) (*url.URL, error) {
	if u, err := secureOIDCURL(origin); err == nil {
		return u, nil
	}
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "http" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("expected an HTTPS URL")
	}
	if ip := net.ParseIP(u.Hostname()); ip == nil || !ip.IsLoopback() {
		return nil, errors.New("expected an HTTPS URL")
	}
	return u, nil
}

// workerHubTransport is how a worker connects to its Hub: the system's roots
// plus the certificate pinned for the Hub when the worker paired.
func workerHubTransport(origin string) http.RoundTripper {
	if u, err := url.Parse(origin); err == nil && u.Scheme == "https" {
		return hubtrust.Transport(origin)
	}
	return http.DefaultTransport
}
