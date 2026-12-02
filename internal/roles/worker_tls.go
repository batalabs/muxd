// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package roles

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/batalabs/muxd/internal/config"
)

// workerCertRenewBefore is how long before expiry a worker asks its Hub for
// a new certificate.
const workerCertRenewBefore = 30 * 24 * time.Hour

// workerTLSDir holds the key and the certificate a Hub's built-in CA issued
// this worker when it paired.
func workerTLSDir() (string, error) {
	dir, err := config.DataDir()
	if err != nil {
		return "", fmt.Errorf("finding data directory: %w", err)
	}
	return filepath.Join(dir, "worker-tls"), nil
}

// newWorkerKey makes the worker's private key and a certificate request for
// it. The key stays on this computer; the Hub only sees the request.
func newWorkerKey() (*ecdsa.PrivateKey, string, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, "", fmt.Errorf("generating the worker key: %w", err)
	}
	der, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{}, key)
	if err != nil {
		return nil, "", fmt.Errorf("creating the certificate request: %w", err)
	}
	return key, base64.StdEncoding.EncodeToString(der), nil
}

// saveWorkerCert checks that certPEM is for key and saves both, readable
// only by this account.
func saveWorkerCert(key crypto.Signer, certPEM []byte) error {
	if _, err := workerKeyPair(key, certPEM); err != nil {
		return err
	}
	dir, err := workerTLSDir()
	if err != nil {
		return err
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return fmt.Errorf("encoding the worker key: %w", err)
	}
	if err := writeWorkerFile(dir, "key.pem", pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})); err != nil {
		return err
	}
	return writeWorkerFile(dir, "cert.pem", certPEM)
}

func workerKeyPair(key crypto.Signer, certPEM []byte) (*tls.Certificate, error) {
	var chain [][]byte
	for rest := certPEM; ; {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			break
		}
		if block.Type == "CERTIFICATE" {
			chain = append(chain, block.Bytes)
		}
	}
	if len(chain) == 0 {
		return nil, errors.New("the Hub returned no worker certificate")
	}
	leaf, err := x509.ParseCertificate(chain[0])
	if err != nil {
		return nil, fmt.Errorf("the Hub returned an invalid worker certificate: %w", err)
	}
	if pub, ok := leaf.PublicKey.(interface{ Equal(crypto.PublicKey) bool }); !ok || !pub.Equal(key.Public()) {
		return nil, errors.New("the Hub returned a certificate for a different key")
	}
	return &tls.Certificate{Certificate: chain, PrivateKey: key, Leaf: leaf}, nil
}

func writeWorkerFile(dir, name string, data []byte) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("creating %s: %w", dir, err)
	}
	file, err := os.CreateTemp(dir, ".worker-tls-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if err := file.Chmod(0o600); err != nil && !errors.Is(err, errors.ErrUnsupported) {
		_ = file.Close()
		return err
	}
	_, writeErr := file.Write(data)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), filepath.Join(dir, name))
}

// removeWorkerCert deletes the worker's key and certificate.
func removeWorkerCert() error {
	dir, err := workerTLSDir()
	if err != nil {
		return err
	}
	if err := os.RemoveAll(dir); err != nil {
		return fmt.Errorf("removing the worker certificate: %w", err)
	}
	return nil
}

// workerCert serves the worker's Hub-issued certificate and swaps in a
// renewed one without a restart.
type workerCert struct {
	mu      sync.Mutex
	current *tls.Certificate
}

// loadWorkerCert returns the saved certificate, or nil when there is none.
func loadWorkerCert() (*workerCert, error) {
	dir, err := workerTLSDir()
	if err != nil {
		return nil, err
	}
	pair, err := tls.LoadX509KeyPair(filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("loading the worker certificate in %s: %w", dir, err)
	}
	if pair.Leaf == nil {
		if pair.Leaf, err = x509.ParseCertificate(pair.Certificate[0]); err != nil {
			return nil, err
		}
	}
	return &workerCert{current: &pair}, nil
}

func (c *workerCert) GetCertificate(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.current, nil
}

func (c *workerCert) needsRenewal(now time.Time) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return now.After(c.current.Leaf.NotAfter.Add(-workerCertRenewBefore))
}

// renew asks the Hub for a new certificate for a new key and serves it.
func (c *workerCert) renew(request func(csr string) (string, error)) error {
	key, csr, err := newWorkerKey()
	if err != nil {
		return err
	}
	certPEM, err := request(csr)
	if err != nil {
		return err
	}
	pair, err := workerKeyPair(key, []byte(certPEM))
	if err != nil {
		return err
	}
	if err := saveWorkerCert(key, []byte(certPEM)); err != nil {
		return err
	}
	c.mu.Lock()
	c.current = pair
	c.mu.Unlock()
	return nil
}

// workerTLSListen is where the worker serves HTTPS for its Hub: the port of
// its approved endpoint on every interface, unless MUXD_WORKER_LISTEN names
// an address.
func workerTLSListen(endpoint string) (string, error) {
	if listen := strings.TrimSpace(os.Getenv("MUXD_WORKER_LISTEN")); listen != "" {
		if _, _, err := net.SplitHostPort(listen); err != nil {
			return "", fmt.Errorf("MUXD_WORKER_LISTEN must be host:port, got %q", listen)
		}
		return listen, nil
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" {
		return "", fmt.Errorf("the worker endpoint %q is not an HTTPS address", endpoint)
	}
	port := u.Port()
	if port == "" {
		port = "443"
	}
	return net.JoinHostPort("0.0.0.0", port), nil
}
