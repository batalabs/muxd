// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/batalabs/muxd/internal/hubtrust"
)

// CertInfo describes the certificate a direct-TLS Hub serves.
type CertInfo struct {
	Subject  string
	Issuer   string
	SANs     []string
	NotAfter time.Time
	// Fingerprint is the server certificate's SHA-256 fingerprint.
	Fingerprint string
	// CAFingerprint is the fingerprint terminals pin: the Hub's CA, or the
	// top certificate of the chain the Hub serves.
	CAFingerprint string
}

// CertSource is where a direct-TLS Hub gets its certificate: its built-in CA
// or files the owner supplies.
type CertSource interface {
	TLSConfig() *tls.Config
	Info() CertInfo
	// Renew issues (built-in) or reloads (files) the certificate now.
	Renew() error
	// CAPEM is the CA certificate devices may install, or nil when there is
	// no private CA to offer.
	CAPEM() []byte
}

// fileCheckInterval bounds how often the certificate files are checked for
// changes. tailscale cert and certbot replace them in place every few weeks.
const fileCheckInterval = 30 * time.Second

// FileCerts serves a certificate and key from files and reloads them when
// either file changes, so renewals need no restart.
type FileCerts struct {
	certPath, keyPath string
	checkEvery        time.Duration

	mu        sync.Mutex
	current   *tls.Certificate
	stamp     string
	lastCheck time.Time
}

// OpenFileCerts loads the pair, failing when it is missing or does not match.
func OpenFileCerts(certPath, keyPath string) (*FileCerts, error) {
	f := &FileCerts{certPath: certPath, keyPath: keyPath, checkEvery: fileCheckInterval}
	cert, stamp, err := f.load()
	if err != nil {
		return nil, err
	}
	f.current, f.stamp, f.lastCheck = cert, stamp, time.Now()
	return f, nil
}

func (f *FileCerts) fileStamp() (string, error) {
	var stamp string
	for _, path := range []string{f.certPath, f.keyPath} {
		info, err := os.Stat(path)
		if err != nil {
			return "", err
		}
		stamp += fmt.Sprintf("%d/%d;", info.ModTime().UnixNano(), info.Size())
	}
	return stamp, nil
}

func (f *FileCerts) load() (*tls.Certificate, string, error) {
	stamp, err := f.fileStamp()
	if err != nil {
		return nil, "", fmt.Errorf("reading the Hub certificate %s and key %s: %w", f.certPath, f.keyPath, err)
	}
	cert, err := tls.LoadX509KeyPair(f.certPath, f.keyPath)
	if err != nil {
		return nil, "", fmt.Errorf("loading the Hub certificate %s and key %s: %w", f.certPath, f.keyPath, err)
	}
	return &cert, stamp, nil
}

// GetCertificate serves the current pair, reloading it when the files
// changed. A pair that fails to load (for example, half written) is ignored
// and the working certificate stays in use until the next check.
func (f *FileCerts) GetCertificate(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if time.Since(f.lastCheck) >= f.checkEvery {
		f.lastCheck = time.Now()
		if stamp, err := f.fileStamp(); err == nil && stamp != f.stamp {
			if cert, stamp, err := f.load(); err == nil {
				f.current, f.stamp = cert, stamp
			} else {
				fmt.Fprintf(os.Stderr, "keeping the current Hub certificate: %v\n", err)
			}
		}
	}
	return f.current, nil
}

// TLSConfig returns the server TLS configuration for the Hub's listener.
func (f *FileCerts) TLSConfig() *tls.Config {
	return &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: f.GetCertificate}
}

// Renew reloads the files now.
func (f *FileCerts) Renew() error {
	cert, stamp, err := f.load()
	if err != nil {
		return err
	}
	f.mu.Lock()
	f.current, f.stamp, f.lastCheck = cert, stamp, time.Now()
	f.mu.Unlock()
	return nil
}

func (f *FileCerts) chain() []*x509.Certificate {
	f.mu.Lock()
	raw := f.current.Certificate
	f.mu.Unlock()
	var chain []*x509.Certificate
	for _, der := range raw {
		if cert, err := x509.ParseCertificate(der); err == nil {
			chain = append(chain, cert)
		}
	}
	return chain
}

// Info describes the served certificate.
func (f *FileCerts) Info() CertInfo {
	chain := f.chain()
	if len(chain) == 0 {
		return CertInfo{}
	}
	leaf, top := chain[0], chain[len(chain)-1]
	return CertInfo{
		Subject: leaf.Subject.CommonName, Issuer: leaf.Issuer.CommonName, SANs: certificateNames(leaf),
		NotAfter: leaf.NotAfter, Fingerprint: hubtrust.Fingerprint(leaf), CAFingerprint: hubtrust.Fingerprint(top),
	}
}

// CAPEM offers the chain's CA when the files include a private one.
func (f *FileCerts) CAPEM() []byte {
	chain := f.chain()
	if len(chain) < 2 || !chain[len(chain)-1].IsCA {
		return nil
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: chain[len(chain)-1].Raw})
}
