// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hubtrust

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

type testCA struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
}

func newTestCA(t *testing.T, name string) testCA {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: name},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return testCA{cert: cert, key: key}
}

// serve starts an HTTPS server whose certificate the CA issued for ips and names.
func (ca testCA) serve(t *testing.T, ips []net.IP, names []string) *httptest.Server {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "hub"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IPAddresses: ips, DNSNames: names, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		KeyUsage: x509.KeyUsageDigitalSignature,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca.cert, &key.PublicKey, ca.key)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	server.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der, ca.cert.Raw}, PrivateKey: key}}}
	server.StartTLS()
	t.Cleanup(server.Close)
	return server
}

func TestFingerprint(t *testing.T) {
	ca := newTestCA(t, "fingerprint")
	got := Fingerprint(ca.cert)
	if len(got) != 95 || strings.Count(got, ":") != 31 || strings.ToUpper(got) != got {
		t.Fatalf("Fingerprint = %q, want 32 uppercase hex pairs separated by colons", got)
	}
	tests := []struct {
		name, in string
		ok       bool
	}{
		{"canonical", got, true},
		{"lowercase without colons", strings.ToLower(strings.ReplaceAll(got, ":", "")), true},
		{"with spaces", strings.ReplaceAll(got, ":", " "), true},
		{"sha256 prefix", "SHA256:" + got, true},
		{"too short", got[:20], false},
		{"not hex", strings.Repeat("ZZ", 32), false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			normalized, err := NormalizeFingerprint(tc.in)
			if tc.ok != (err == nil) {
				t.Fatalf("NormalizeFingerprint(%q) error = %v", tc.in, err)
			}
			if tc.ok && normalized != got {
				t.Fatalf("normalized = %q, want %q", normalized, got)
			}
		})
	}
}

func TestStoreSavesPinsByOrigin(t *testing.T) {
	store := Store{Path: filepath.Join(t.TempDir(), "muxd", "hub-pins.json")}
	if _, found, err := store.Get("https://192.168.1.10:4097"); err != nil || found {
		t.Fatalf("empty store: found=%v err=%v", found, err)
	}
	first, second := newTestCA(t, "first"), newTestCA(t, "second")
	if err := store.Save("https://192.168.1.10:4097", first.cert); err != nil {
		t.Fatal(err)
	}
	if err := store.Save("https://box.lan:4097", second.cert); err != nil {
		t.Fatal(err)
	}
	got, found, err := store.Get("https://192.168.1.10:4097")
	if err != nil || !found || !got.Equal(first.cert) {
		t.Fatalf("Get first: found=%v err=%v", found, err)
	}
	got, found, err = store.Get("https://box.lan:4097")
	if err != nil || !found || !got.Equal(second.cert) {
		t.Fatalf("Get second: found=%v err=%v", found, err)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(store.Path)
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("pin file mode = %v, %v", info.Mode().Perm(), err)
		}
	}
	if err := store.Remove("https://box.lan:4097"); err != nil {
		t.Fatal(err)
	}
	if _, found, _ := store.Get("https://box.lan:4097"); found {
		t.Fatal("Remove kept the pin")
	}
}

func TestProbeReportsAnUnknownCertificate(t *testing.T) {
	ca := newTestCA(t, "probe")
	server := ca.serve(t, []net.IP{net.ParseIP("127.0.0.1")}, nil)
	_, err := Probe(context.Background(), server.URL, nil)
	var untrusted *UntrustedError
	if !errors.As(err, &untrusted) {
		t.Fatalf("Probe error = %v, want *UntrustedError", err)
	}
	if untrusted.Fingerprint != Fingerprint(ca.cert) || untrusted.PinnedFingerprint != "" || !untrusted.Certificate.Equal(ca.cert) {
		t.Fatalf("untrusted = %+v, want the CA's fingerprint and no pin", untrusted)
	}
	if !strings.Contains(untrusted.Error(), server.URL) {
		t.Fatalf("error %q does not name the Hub", untrusted.Error())
	}
}

func TestPinnedTransport(t *testing.T) {
	ca := newTestCA(t, "pinned")
	server := ca.serve(t, []net.IP{net.ParseIP("127.0.0.1")}, nil)

	t.Run("a pinned CA connects", func(t *testing.T) {
		client := &http.Client{Transport: TransportFor(server.URL, ca.cert), Timeout: 5 * time.Second}
		resp, err := client.Get(server.URL)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if _, err := Probe(context.Background(), server.URL, ca.cert); err != nil {
			t.Fatalf("Probe with the pin: %v", err)
		}
	})

	t.Run("a changed certificate is refused and names both fingerprints", func(t *testing.T) {
		other := newTestCA(t, "other")
		client := &http.Client{Transport: TransportFor(server.URL, other.cert), Timeout: 5 * time.Second}
		_, err := client.Get(server.URL)
		var untrusted *UntrustedError
		if !errors.As(err, &untrusted) {
			t.Fatalf("error = %v, want *UntrustedError", err)
		}
		if untrusted.PinnedFingerprint != Fingerprint(other.cert) || untrusted.Fingerprint != Fingerprint(ca.cert) {
			t.Fatalf("untrusted = %+v", untrusted)
		}
		if !strings.Contains(untrusted.Error(), "changed") {
			t.Fatalf("error %q does not say the certificate changed", untrusted.Error())
		}
	})

	t.Run("a pin does not excuse the wrong host name", func(t *testing.T) {
		named := ca.serve(t, nil, []string{"elsewhere.example"})
		client := &http.Client{Transport: TransportFor(named.URL, ca.cert), Timeout: 5 * time.Second}
		_, err := client.Get(named.URL)
		var hostname x509.HostnameError
		if !errors.As(err, &hostname) {
			t.Fatalf("error = %v, want x509.HostnameError", err)
		}
	})
}

func TestTransportReadsTheStore(t *testing.T) {
	ca := newTestCA(t, "store")
	server := ca.serve(t, []net.IP{net.ParseIP("127.0.0.1")}, nil)
	store := Store{Path: filepath.Join(t.TempDir(), "hub-pins.json")}
	client := &http.Client{Transport: store.Transport(server.URL), Timeout: 5 * time.Second}
	if _, err := client.Get(server.URL); err == nil {
		t.Fatal("connected before the certificate was pinned")
	}
	if err := store.Save(server.URL, ca.cert); err != nil {
		t.Fatal(err)
	}
	client = &http.Client{Transport: store.Transport(server.URL), Timeout: 5 * time.Second}
	resp, err := client.Get(server.URL)
	if err != nil {
		t.Fatalf("pinned connection failed: %v", err)
	}
	resp.Body.Close()
}
