// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package daemon

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/batalabs/muxd/internal/hubtrust"
)

// privateHub serves /api/health over HTTPS with a certificate from a private
// CA, like a Hub in built-in TLS mode, and returns that CA.
func privateHub(t *testing.T) (string, *x509.Certificate) {
	t.Helper()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	caTmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test Hub CA"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageCertSign}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	ca, _ := x509.ParseCertificate(caDER)
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	leafTmpl := &x509.Certificate{SerialNumber: big.NewInt(2), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	leafDER, err := x509.CreateCertificate(rand.Reader, leafTmpl, ca, &key.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"status":"ok","mode":"hub"}`))
	}))
	cert := tls.Certificate{Certificate: [][]byte{leafDER, caDER}, PrivateKey: key}
	server.Listener = tls.NewListener(server.Listener, &tls.Config{Certificates: []tls.Certificate{cert}})
	server.Start()
	t.Cleanup(server.Close)
	return strings.Replace(server.URL, "http://", "https://", 1), ca
}

func TestAccountClientTrustsThePinnedHub(t *testing.T) {
	origin, ca := privateHub(t)
	client := NewDaemonClient(0)
	client.SetBaseURL(origin + "/api/account/nodes/worker-1")
	client.RestrictRedirects()
	if _, err := client.HealthCheck(); err == nil {
		t.Fatal("trusted a private Hub certificate before it was pinned")
	}
	if err := (hubtrust.Store{}).Save(origin, ca); err != nil {
		t.Fatal(err)
	}
	client = NewDaemonClient(0)
	client.SetBaseURL(origin)
	client.RestrictRedirects()
	info, err := client.HealthCheck()
	if err != nil || info.Mode != "hub" {
		t.Fatalf("pinned Hub health check = %+v, %v", info, err)
	}
}
