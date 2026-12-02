// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

// Package hubtrust decides which certificates a terminal or worker accepts
// from a Hub: the system's trusted roots, plus one certificate per Hub origin
// that the user confirmed by its SHA-256 fingerprint (trust on first use).
package hubtrust

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Fingerprint is the SHA-256 digest of the certificate's DER encoding, as 32
// uppercase hex pairs separated by colons.
func Fingerprint(cert *x509.Certificate) string {
	sum := sha256.Sum256(cert.Raw)
	return formatFingerprint(sum[:])
}

func formatFingerprint(sum []byte) string {
	pairs := make([]string, len(sum))
	for i, b := range sum {
		pairs[i] = strings.ToUpper(hex.EncodeToString([]byte{b}))
	}
	return strings.Join(pairs, ":")
}

// NormalizeFingerprint accepts a fingerprint as people copy it (any case,
// with or without colons or spaces, an optional "SHA256:" prefix) and
// returns the canonical form Fingerprint produces.
func NormalizeFingerprint(value string) (string, error) {
	value = strings.TrimSpace(value)
	if len(value) > 7 && strings.EqualFold(value[:7], "sha256:") {
		value = value[7:]
	}
	value = strings.NewReplacer(":", "", " ", "", "-", "").Replace(value)
	raw, err := hex.DecodeString(value)
	if err != nil || len(raw) != sha256.Size {
		return "", errors.New("a certificate fingerprint is 64 hex digits (SHA-256), as the Hub prints it")
	}
	return formatFingerprint(raw), nil
}

// UntrustedError reports a Hub certificate that neither the system's roots
// nor the Hub's pinned certificate vouch for. Certificate is the top of the
// chain the Hub presented: its CA when it sent one, otherwise its own
// certificate. That is the certificate to pin.
type UntrustedError struct {
	Origin            string
	Fingerprint       string
	Certificate       *x509.Certificate
	PinnedFingerprint string // empty when nothing is pinned for Origin
}

func (e *UntrustedError) Error() string {
	if e.PinnedFingerprint != "" {
		return fmt.Sprintf("the certificate of the Hub at %s changed: it presented %s, but this computer trusts %s. "+
			"If the Hub owner changed it, confirm the new fingerprint on the Hub's Settings page and run muxd setup %s --fingerprint <new-fingerprint>",
			e.Origin, e.Fingerprint, e.PinnedFingerprint, e.Origin)
	}
	return fmt.Sprintf("the certificate of the Hub at %s is not trusted by this computer (fingerprint %s)", e.Origin, e.Fingerprint)
}

// tlsConfig accepts a server certificate for the origin's host when roots
// (nil: the system's) verify it, or when it chains to pinned. A pin never
// excuses a certificate issued for another host name.
func tlsConfig(origin string, roots *x509.CertPool, pinned *x509.Certificate) *tls.Config {
	host := originHost(origin)
	return &tls.Config{
		MinVersion: tls.VersionTLS12,
		ServerName: host,
		// Verification happens in VerifyConnection so a Hub's private CA can
		// be accepted alongside, never instead of, the system's roots.
		InsecureSkipVerify: true,
		VerifyConnection: func(state tls.ConnectionState) error {
			return verifyChain(origin, host, state.PeerCertificates, roots, pinned)
		},
	}
}

func verifyChain(origin, host string, chain []*x509.Certificate, roots *x509.CertPool, pinned *x509.Certificate) error {
	if len(chain) == 0 {
		return errors.New("the Hub presented no certificate")
	}
	intermediates := x509.NewCertPool()
	for _, cert := range chain[1:] {
		intermediates.AddCert(cert)
	}
	opts := x509.VerifyOptions{DNSName: host, Intermediates: intermediates, Roots: roots}
	_, systemErr := chain[0].Verify(opts)
	if systemErr == nil {
		return nil
	}
	var hostname x509.HostnameError
	if errors.As(systemErr, &hostname) {
		return systemErr
	}
	top := chain[len(chain)-1]
	untrusted := &UntrustedError{Origin: origin, Fingerprint: Fingerprint(top), Certificate: top}
	if pinned == nil {
		return untrusted
	}
	untrusted.PinnedFingerprint = Fingerprint(pinned)
	pinPool := x509.NewCertPool()
	pinPool.AddCert(pinned)
	opts.Roots = pinPool
	_, err := chain[0].Verify(opts)
	if err == nil {
		return nil
	}
	if errors.As(err, &hostname) {
		return err
	}
	var invalid x509.CertificateInvalidError
	if errors.As(err, &invalid) {
		return fmt.Errorf("the Hub's certificate at %s is not valid: %w", origin, err)
	}
	return untrusted
}

// TransportFor returns an HTTP transport for origin that trusts the system's
// roots plus pinned (which may be nil). It starts from http.DefaultTransport,
// keeping its proxy settings and any root pool configured on it.
func TransportFor(origin string, pinned *x509.Certificate) *http.Transport {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = tlsConfig(origin, defaultRoots(), pinned)
	return transport
}

// defaultRoots is the root pool configured on http.DefaultTransport, or nil
// for the system's roots.
func defaultRoots() *x509.CertPool {
	if transport, ok := http.DefaultTransport.(*http.Transport); ok && transport.TLSClientConfig != nil {
		return transport.TLSClientConfig.RootCAs
	}
	return nil
}

// Transport returns the transport for origin with this computer's saved pin.
// A pin file that cannot be read is treated as no pin, so the connection
// falls back to the system's roots rather than trusting anything more.
func Transport(origin string) *http.Transport {
	return Store{}.Transport(origin)
}

// Transport returns the transport for origin with the pin saved in s.
func (s Store) Transport(origin string) *http.Transport {
	pinned, _, _ := s.Get(origin)
	return TransportFor(origin, pinned)
}

// Probe connects to origin and verifies its certificate as a pinned client
// would. It returns the top certificate of the presented chain. When the
// certificate is not trusted, the error is an *UntrustedError.
func Probe(ctx context.Context, origin string, pinned *x509.Certificate) (*x509.Certificate, error) {
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" {
		return nil, fmt.Errorf("%s is not an HTTPS address", origin)
	}
	address := u.Host
	if u.Port() == "" {
		address = net.JoinHostPort(u.Hostname(), "443")
	}
	dialer := &tls.Dialer{NetDialer: &net.Dialer{Timeout: 8 * time.Second}, Config: tlsConfig(origin, defaultRoots(), pinned)}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	conn, err := dialer.DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	chain := conn.(*tls.Conn).ConnectionState().PeerCertificates
	return chain[len(chain)-1], nil
}

func originHost(origin string) string {
	u, err := url.Parse(origin)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

// CanonicalOrigin is the key pins are stored under: scheme and host,
// lowercased, without a trailing slash.
func CanonicalOrigin(origin string) string {
	return strings.ToLower(strings.TrimRight(strings.TrimSpace(origin), "/"))
}
