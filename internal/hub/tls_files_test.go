// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// writeIssuedPair writes a certificate for names, issued by b's CA, the way
// tailscale cert or certbot leave a pair on disk.
func writeIssuedPair(t *testing.T, b *BuiltinCerts, certPath, keyPath string, names []string, modified time.Time) *x509.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := b.sign(&key.PublicKey, names, names[0], time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	keyPEM, err := encodePrivateKeyPEM(key)
	if err != nil {
		t.Fatal(err)
	}
	chain := append(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), b.CAPEM()...)
	if err := os.WriteFile(certPath, chain, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, keyPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{certPath, keyPath} {
		if err := os.Chtimes(path, modified, modified); err != nil {
			t.Fatal(err)
		}
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return leaf
}

func TestFileCertsReloadsWhenFilesChange(t *testing.T) {
	ca, err := openBuiltinCerts(t.TempDir(), []string{"ca.test"}, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	certPath, keyPath := filepath.Join(dir, "box.crt"), filepath.Join(dir, "box.key")
	modified := time.Now().Add(-time.Hour)
	first := writeIssuedPair(t, ca, certPath, keyPath, []string{"box.tail1234.ts.net"}, modified)

	files, err := OpenFileCerts(certPath, keyPath)
	if err != nil {
		t.Fatal(err)
	}
	files.checkEvery = 0
	current := func() *x509.Certificate {
		t.Helper()
		cert, err := files.GetCertificate(&tls.ClientHelloInfo{})
		if err != nil {
			t.Fatal(err)
		}
		leaf, err := x509.ParseCertificate(cert.Certificate[0])
		if err != nil {
			t.Fatal(err)
		}
		return leaf
	}
	if !current().Equal(first) {
		t.Fatal("did not serve the configured certificate")
	}

	t.Run("a renewed pair is picked up without a restart", func(t *testing.T) {
		renewed := writeIssuedPair(t, ca, certPath, keyPath, []string{"box.tail1234.ts.net"}, modified.Add(30*time.Minute))
		if !current().Equal(renewed) {
			t.Fatal("kept serving the old certificate after the files changed")
		}
	})

	t.Run("a half-written pair keeps the working certificate", func(t *testing.T) {
		before := current()
		if err := os.WriteFile(keyPath, []byte("partial"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(keyPath, modified.Add(time.Hour), modified.Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		if !current().Equal(before) {
			t.Fatal("replaced a working certificate with a broken pair")
		}
	})

	info := files.Info()
	if info.Subject != "box.tail1234.ts.net" || info.CAFingerprint == "" || info.CAFingerprint == info.Fingerprint {
		t.Fatalf("Info = %+v, want the leaf subject and the chain's CA fingerprint", info)
	}
	if !strings.Contains(string(files.CAPEM()), "CERTIFICATE") {
		t.Fatal("a private CA in the chain should be offered for download")
	}
}

func TestOpenFileCertsReportsBadPaths(t *testing.T) {
	_, err := OpenFileCerts(filepath.Join(t.TempDir(), "missing.crt"), filepath.Join(t.TempDir(), "missing.key"))
	if err == nil || !strings.Contains(err.Error(), "missing.crt") {
		t.Fatalf("error = %v, want one naming the certificate path", err)
	}
}
