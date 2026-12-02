// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/batalabs/muxd/internal/hubtrust"
)

const (
	builtinCALifetime     = 10 * 365 * 24 * time.Hour
	builtinServerLifetime = 90 * 24 * time.Hour
	// builtinRenewBefore is how long before expiry the server certificate is
	// replaced. Renewal happens on the next TLS handshake, so a Hub that runs
	// for months never serves an expired certificate.
	builtinRenewBefore = 30 * 24 * time.Hour
)

// TLSDir is the directory, inside the muxd data directory, that holds the
// built-in CA and the Hub's server certificate.
const TLSDir = "hub-tls"

// BuiltinCerts is the Hub's private certificate authority and the server
// certificate it issues for the Hub's own addresses. The CA key stays on disk
// with mode 0600 and in this process; only the CA certificate is shared.
type BuiltinCerts struct {
	dir   string
	names []string
	now   func() time.Time
	ca    *x509.Certificate
	caKey crypto.Signer

	mu      sync.Mutex
	current *tls.Certificate
	leaf    *x509.Certificate
}

// OpenBuiltinCerts loads the CA and server certificate from dir, creating
// the CA on first start and issuing a server certificate for names whenever
// the saved one is missing, expiring, or does not cover every name.
func OpenBuiltinCerts(dir string, names []string) (*BuiltinCerts, error) {
	return openBuiltinCerts(dir, names, time.Now)
}

func openBuiltinCerts(dir string, names []string, now func() time.Time) (*BuiltinCerts, error) {
	if len(names) == 0 {
		return nil, errors.New("the Hub certificate needs at least one address")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("creating %s: %w", dir, err)
	}
	b := &BuiltinCerts{dir: dir, names: names, now: now}
	if err := b.loadOrCreateCA(); err != nil {
		return nil, err
	}
	if cert, leaf, err := b.loadServer(); err == nil {
		b.current, b.leaf = cert, leaf
	}
	if b.needsServer(b.leaf) {
		if err := b.issueServer(); err != nil {
			return nil, err
		}
	}
	return b, nil
}

func (b *BuiltinCerts) path(name string) string { return filepath.Join(b.dir, name) }

func (b *BuiltinCerts) loadOrCreateCA() error {
	certPEM, certErr := os.ReadFile(b.path("ca.pem"))
	keyPEM, keyErr := os.ReadFile(b.path("ca-key.pem"))
	if errors.Is(certErr, os.ErrNotExist) && errors.Is(keyErr, os.ErrNotExist) {
		return b.createCA()
	}
	if certErr != nil {
		return fmt.Errorf("reading the Hub CA %s: %w", b.path("ca.pem"), certErr)
	}
	if keyErr != nil {
		return fmt.Errorf("reading the Hub CA key %s: %w", b.path("ca-key.pem"), keyErr)
	}
	ca, err := parseCertificatePEM(certPEM)
	if err != nil {
		return fmt.Errorf("reading the Hub CA %s: %w", b.path("ca.pem"), err)
	}
	key, err := parsePrivateKeyPEM(keyPEM)
	if err != nil || !publicKeysMatch(ca.PublicKey, key.Public()) {
		return fmt.Errorf("the Hub CA key %s is damaged or does not match ca.pem; restore it from a backup, "+
			"or remove the %s directory to create a new CA (every device must then confirm the new fingerprint)", b.path("ca-key.pem"), b.dir)
	}
	b.ca, b.caKey = ca, key
	return nil
}

func (b *BuiltinCerts) createCA() error {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return fmt.Errorf("generating the Hub CA key: %w", err)
	}
	host, _ := os.Hostname()
	now := b.now()
	tmpl := &x509.Certificate{
		SerialNumber: randomSerial(), Subject: pkix.Name{CommonName: "muxd Hub CA " + host, Organization: []string{"muxd"}},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(builtinCALifetime),
		IsCA: true, BasicConstraintsValid: true, MaxPathLenZero: true,
		KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return fmt.Errorf("creating the Hub CA: %w", err)
	}
	keyPEM, err := encodePrivateKeyPEM(key)
	if err != nil {
		return err
	}
	if err := writePrivateFile(b.path("ca-key.pem"), keyPEM); err != nil {
		return err
	}
	if err := writePrivateFile(b.path("ca.pem"), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})); err != nil {
		return err
	}
	b.ca, err = x509.ParseCertificate(der)
	b.caKey = key
	return err
}

func (b *BuiltinCerts) loadServer() (*tls.Certificate, *x509.Certificate, error) {
	cert, err := tls.LoadX509KeyPair(b.path("server.pem"), b.path("server-key.pem"))
	if err != nil {
		return nil, nil, err
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		return nil, nil, err
	}
	cert.Leaf = leaf
	return &cert, leaf, nil
}

// needsServer reports whether leaf must be replaced: missing, not issued by
// this CA, inside the renewal window, or for a different set of names.
func (b *BuiltinCerts) needsServer(leaf *x509.Certificate) bool {
	if leaf == nil || leaf.CheckSignatureFrom(b.ca) != nil || b.now().After(leaf.NotAfter.Add(-builtinRenewBefore)) {
		return true
	}
	have := certificateNames(leaf)
	want := slices.Clone(b.names)
	slices.Sort(have)
	slices.Sort(want)
	return !slices.Equal(have, want)
}

func certificateNames(cert *x509.Certificate) []string {
	names := slices.Clone(cert.DNSNames)
	for _, ip := range cert.IPAddresses {
		names = append(names, ip.String())
	}
	return names
}

// issueServer replaces the server certificate. The caller holds b.mu or has
// not shared b yet.
func (b *BuiltinCerts) issueServer() error {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return fmt.Errorf("generating the Hub server key: %w", err)
	}
	der, err := b.sign(&key.PublicKey, b.names, b.names[0], builtinServerLifetime)
	if err != nil {
		return err
	}
	keyPEM, err := encodePrivateKeyPEM(key)
	if err != nil {
		return err
	}
	chainPEM := append(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: b.ca.Raw})...)
	if err := writePrivateFile(b.path("server-key.pem"), keyPEM); err != nil {
		return err
	}
	if err := writePrivateFile(b.path("server.pem"), chainPEM); err != nil {
		return err
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		return err
	}
	b.leaf = leaf
	b.current = &tls.Certificate{Certificate: [][]byte{der, b.ca.Raw}, PrivateKey: key, Leaf: leaf}
	return nil
}

// sign issues a server certificate for names, signed by the CA.
func (b *BuiltinCerts) sign(pub crypto.PublicKey, names []string, commonName string, lifetime time.Duration) ([]byte, error) {
	now := b.now()
	tmpl := &x509.Certificate{
		SerialNumber: randomSerial(), Subject: pkix.Name{CommonName: commonName},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(lifetime),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}
	for _, name := range names {
		if ip := net.ParseIP(name); ip != nil {
			tmpl.IPAddresses = append(tmpl.IPAddresses, ip)
		} else {
			tmpl.DNSNames = append(tmpl.DNSNames, name)
		}
	}
	if tmpl.NotAfter.After(b.ca.NotAfter) {
		tmpl.NotAfter = b.ca.NotAfter
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, b.ca, pub, b.caKey)
	if err != nil {
		return nil, fmt.Errorf("issuing a certificate for %s: %w", strings.Join(names, ", "), err)
	}
	return der, nil
}

// GetCertificate serves the current server certificate, renewing it first
// when it is inside the renewal window.
func (b *BuiltinCerts) GetCertificate(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.needsServer(b.leaf) {
		if err := b.issueServer(); err != nil {
			fmt.Fprintf(os.Stderr, "renewing the Hub certificate: %v\n", err)
			if b.current == nil || b.now().After(b.leaf.NotAfter) {
				return nil, err
			}
		}
	}
	return b.current, nil
}

// TLSConfig returns the server TLS configuration for the Hub's listener.
func (b *BuiltinCerts) TLSConfig() *tls.Config {
	return &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: b.GetCertificate}
}

// Renew issues a new server certificate now.
func (b *BuiltinCerts) Renew() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.issueServer()
}

// CA returns the CA certificate.
func (b *BuiltinCerts) CA() *x509.Certificate { return b.ca }

// CAPEM returns the CA certificate, PEM encoded, for devices to install.
func (b *BuiltinCerts) CAPEM() []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: b.ca.Raw})
}

// Info describes the current server certificate for the Settings page.
func (b *BuiltinCerts) Info() CertInfo {
	b.mu.Lock()
	leaf := b.leaf
	b.mu.Unlock()
	return CertInfo{
		Subject: leaf.Subject.CommonName, Issuer: leaf.Issuer.CommonName, SANs: certificateNames(leaf),
		NotAfter: leaf.NotAfter, Fingerprint: hubtrust.Fingerprint(leaf), CAFingerprint: hubtrust.Fingerprint(b.ca),
	}
}

func randomSerial() *big.Int {
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		return big.NewInt(time.Now().UnixNano())
	}
	return serial.Add(serial, big.NewInt(1))
}

func parseCertificatePEM(raw []byte) (*x509.Certificate, error) {
	block, _ := pem.Decode(raw)
	if block == nil || block.Type != "CERTIFICATE" {
		return nil, errors.New("not a PEM certificate")
	}
	return x509.ParseCertificate(block.Bytes)
}

func parsePrivateKeyPEM(raw []byte) (crypto.Signer, error) {
	block, _ := pem.Decode(raw)
	if block == nil {
		return nil, errors.New("not a PEM private key")
	}
	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	signer, ok := key.(crypto.Signer)
	if !ok {
		return nil, errors.New("unsupported private key")
	}
	return signer, nil
}

func encodePrivateKeyPEM(key crypto.PrivateKey) ([]byte, error) {
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, fmt.Errorf("encoding a private key: %w", err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), nil
}

func publicKeysMatch(a, b crypto.PublicKey) bool {
	key, ok := a.(interface{ Equal(crypto.PublicKey) bool })
	return ok && key.Equal(b)
}
