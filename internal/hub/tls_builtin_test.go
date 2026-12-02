// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"crypto/tls"
	"crypto/x509"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/batalabs/muxd/internal/hubtrust"
)

type fakeClock struct{ now time.Time }

func (c *fakeClock) Now() time.Time { return c.now }

func serverLeaf(t *testing.T, b *BuiltinCerts) (*x509.Certificate, *tls.Certificate) {
	t.Helper()
	cert, err := b.GetCertificate(&tls.ClientHelloInfo{})
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	return leaf, cert
}

func TestBuiltinCertsCreatesCAAndServerCertificate(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "hub-tls")
	clock := &fakeClock{now: time.Now()}
	names := []string{"192.168.1.10", "box.lan", "fd00::5"}
	b, err := openBuiltinCerts(dir, names, clock.Now)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"ca.pem", "ca-key.pem", "server.pem", "server-key.pem"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatalf("%s was not written: %v", name, err)
		}
	}
	if runtime.GOOS != "windows" {
		for _, name := range []string{"ca-key.pem", "server-key.pem"} {
			info, err := os.Stat(filepath.Join(dir, name))
			if err != nil || info.Mode().Perm() != 0o600 {
				t.Fatalf("%s mode = %v, want 0600", name, info.Mode().Perm())
			}
		}
	}
	leaf, cert := serverLeaf(t, b)
	if len(cert.Certificate) != 2 {
		t.Fatalf("the Hub presents %d certificates; it must send its CA so terminals can pin it", len(cert.Certificate))
	}
	roots := x509.NewCertPool()
	roots.AddCert(b.CA())
	for _, name := range names {
		if _, err := leaf.Verify(x509.VerifyOptions{DNSName: name, Roots: roots}); err != nil {
			t.Fatalf("server certificate does not verify for %s: %v", name, err)
		}
	}
	if !b.CA().IsCA || b.CA().NotAfter.Sub(clock.now) < 9*365*24*time.Hour {
		t.Fatalf("CA should be a long-lived CA certificate")
	}
	if strings.Contains(string(b.CAPEM()), "PRIVATE KEY") {
		t.Fatal("CAPEM leaked the CA key")
	}
	info := b.Info()
	if info.CAFingerprint != hubtrust.Fingerprint(b.CA()) || len(info.SANs) != 3 || !info.NotAfter.Equal(leaf.NotAfter) {
		t.Fatalf("Info = %+v", info)
	}
}

func TestBuiltinCertsKeepsTheCAAcrossRestarts(t *testing.T) {
	dir := t.TempDir()
	clock := &fakeClock{now: time.Now()}
	first, err := openBuiltinCerts(dir, []string{"192.168.1.10"}, clock.Now)
	if err != nil {
		t.Fatal(err)
	}
	firstLeaf, _ := serverLeaf(t, first)

	t.Run("same names keep the server certificate", func(t *testing.T) {
		again, err := openBuiltinCerts(dir, []string{"192.168.1.10"}, clock.Now)
		if err != nil {
			t.Fatal(err)
		}
		leaf, _ := serverLeaf(t, again)
		if !again.CA().Equal(first.CA()) || leaf.SerialNumber.Cmp(firstLeaf.SerialNumber) != 0 {
			t.Fatal("restart replaced a valid CA or server certificate")
		}
	})

	t.Run("new names reissue the server certificate from the same CA", func(t *testing.T) {
		again, err := openBuiltinCerts(dir, []string{"192.168.1.10", "100.64.0.7"}, clock.Now)
		if err != nil {
			t.Fatal(err)
		}
		leaf, _ := serverLeaf(t, again)
		if !again.CA().Equal(first.CA()) {
			t.Fatal("changing addresses replaced the CA, so every device would need to confirm it again")
		}
		if err := leaf.VerifyHostname("100.64.0.7"); err != nil {
			t.Fatalf("reissued certificate misses the new address: %v", err)
		}
	})
}

func TestBuiltinCertsRenewsBeforeExpiry(t *testing.T) {
	clock := &fakeClock{now: time.Now()}
	b, err := openBuiltinCerts(t.TempDir(), []string{"192.168.1.10"}, clock.Now)
	if err != nil {
		t.Fatal(err)
	}
	original, _ := serverLeaf(t, b)

	clock.now = original.NotAfter.Add(-builtinRenewBefore - time.Hour)
	same, _ := serverLeaf(t, b)
	if same.SerialNumber.Cmp(original.SerialNumber) != 0 {
		t.Fatal("renewed too early")
	}

	clock.now = original.NotAfter.Add(-builtinRenewBefore + time.Hour)
	renewed, _ := serverLeaf(t, b)
	if renewed.SerialNumber.Cmp(original.SerialNumber) == 0 || !renewed.NotAfter.After(original.NotAfter) {
		t.Fatal("did not renew inside the renewal window")
	}
	if err := renewed.CheckSignatureFrom(b.CA()); err != nil {
		t.Fatalf("renewed certificate is not signed by the CA: %v", err)
	}

	if err := b.Renew(); err != nil {
		t.Fatal(err)
	}
	forced, _ := serverLeaf(t, b)
	if forced.SerialNumber.Cmp(renewed.SerialNumber) == 0 {
		t.Fatal("Renew did not issue a new certificate")
	}
	reopened, err := openBuiltinCerts(b.dir, []string{"192.168.1.10"}, clock.Now)
	if err != nil {
		t.Fatal(err)
	}
	stored, _ := serverLeaf(t, reopened)
	if stored.SerialNumber.Cmp(forced.SerialNumber) != 0 {
		t.Fatal("renewed certificate was not saved")
	}
}

func TestBuiltinCertsRefusesADamagedCAKey(t *testing.T) {
	dir := t.TempDir()
	if _, err := openBuiltinCerts(dir, []string{"192.168.1.10"}, time.Now); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ca-key.pem"), []byte("garbage"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := openBuiltinCerts(dir, []string{"192.168.1.10"}, time.Now)
	if err == nil || !strings.Contains(err.Error(), "ca-key.pem") {
		t.Fatalf("error = %v, want one naming ca-key.pem (silently making a new CA would break every pinned device)", err)
	}
}
