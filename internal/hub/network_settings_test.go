// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/batalabs/muxd/internal/hubtrust"
)

// networkHub is a direct built-in TLS Hub with an owner and a member signed in.
type networkHub struct {
	h             *Hub
	origin        string
	configPath    string
	owner, member *http.Client
	transport     http.RoundTripper
}

func newNetworkHub(t *testing.T) *networkHub {
	t.Helper()
	h, origin, start := startDirectHub(t, TLSBuiltin)
	path := filepath.Join(t.TempDir(), NetworkConfigFile)
	h.network.ConfigPath = path
	if err := SaveNetworkConfig(path, h.network.Config); err != nil {
		t.Fatal(err)
	}
	transport := hubtrust.TransportFor(origin, h.network.Certs.(*BuiltinCerts).CA())
	owner := directBrowser(t, transport)
	if resp := createOwner(t, owner, origin, start.SetupCode); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("setup status = %d", resp.StatusCode)
	}
	f := &networkHub{h: h, origin: origin, configPath: path, owner: owner, transport: transport}
	link := f.post(t, owner, "/access/members/invite", url.Values{})
	secret := regexpFind(link.body, `/join/([A-Za-z0-9_-]+)`)
	if secret == "" {
		t.Fatalf("no invite link in %d response", link.status)
	}
	f.member = directBrowser(t, transport)
	joined := f.post(t, f.member, "/join/"+secret, url.Values{"username": {"alice"}, "password": {"alice password 1"}, "confirm": {"alice password 1"}})
	if joined.status != http.StatusSeeOther {
		t.Fatalf("join status = %d", joined.status)
	}
	return f
}

func regexpFind(body, pattern string) string {
	m := regexp.MustCompile(pattern).FindStringSubmatch(body)
	if len(m) < 2 {
		return ""
	}
	return m[1]
}

func (f *networkHub) do(t *testing.T, client *http.Client, method, path string, form url.Values, origin string) pageResult {
	t.Helper()
	var body *strings.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	} else {
		body = strings.NewReader("")
	}
	req, err := http.NewRequest(method, f.origin+path, body)
	if err != nil {
		t.Fatal(err)
	}
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return pageResult{status: resp.StatusCode, location: resp.Header.Get("Location"), body: string(raw)}
}

func (f *networkHub) get(t *testing.T, client *http.Client, path, header, value string) pageResult {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, f.origin+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set(header, value)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return pageResult{status: resp.StatusCode, body: string(raw)}
}

func (f *networkHub) post(t *testing.T, client *http.Client, path string, form url.Values) pageResult {
	t.Helper()
	return f.do(t, client, http.MethodPost, path, form, f.origin)
}

func TestSettingsNetworkSection(t *testing.T) {
	f := newNetworkHub(t)
	fingerprint := hubtrust.Fingerprint(f.h.network.Certs.(*BuiltinCerts).CA())

	t.Run("the owner sees the network details", func(t *testing.T) {
		// The server-rendered section, as served without the React bundle.
		page := f.get(t, f.owner, "/settings", "HX-Request", "true")
		for _, want := range []string{fingerprint, "builtin", f.origin, "/network/ca.pem", "127.0.0.1", "Worker on this machine"} {
			if !strings.Contains(page.body, want) {
				t.Errorf("Settings does not show %q", want)
			}
		}
		if page.status != http.StatusOK {
			t.Fatalf("status = %d", page.status)
		}
		// The React page's data.
		data := f.get(t, f.owner, "/settings", "Accept", "application/json")
		var payload struct{ Network networkView }
		if err := json.Unmarshal([]byte(data.body), &payload); err != nil {
			t.Fatalf("settings payload: %v", err)
		}
		n := payload.Network
		if n.Fingerprint != fingerprint || n.Mode != "builtin" || n.PublicOrigin != f.origin || !n.CADownload || len(n.Modes) != 4 {
			t.Fatalf("settings payload = %+v", n)
		}
	})

	t.Run("a member cannot open or change it", func(t *testing.T) {
		if page := f.do(t, f.member, http.MethodGet, "/settings", nil, ""); page.status != http.StatusForbidden {
			t.Fatalf("member GET /settings = %d", page.status)
		}
		form := url.Values{"tls_mode": {"http-private"}, "public_origin": {"http://127.0.0.1:4097"}, "listen": {"127.0.0.1:4097"}}
		if page := f.post(t, f.member, "/settings/network", form); page.status != http.StatusForbidden {
			t.Fatalf("member POST /settings/network = %d", page.status)
		}
		if page := f.post(t, f.member, "/settings/network/renew", url.Values{}); page.status != http.StatusForbidden {
			t.Fatalf("member POST /settings/network/renew = %d", page.status)
		}
	})

	t.Run("a cross-origin change is refused", func(t *testing.T) {
		page := f.do(t, f.owner, http.MethodPost, "/settings/network", url.Values{"tls_mode": {"proxy"}}, "https://evil.example")
		if page.status != http.StatusForbidden {
			t.Fatalf("cross-origin POST = %d", page.status)
		}
	})

	t.Run("an invalid change is explained and not saved", func(t *testing.T) {
		form := url.Values{"tls_mode": {"http-private"}, "public_origin": {"http://127.0.0.1:4097"}, "listen": {"0.0.0.0:4097"}}
		page := f.post(t, f.owner, "/settings/network", form)
		if page.status != http.StatusBadRequest || !strings.Contains(page.body, "private") {
			t.Fatalf("status = %d", page.status)
		}
		saved, _, _ := LoadNetworkConfig(f.configPath)
		if saved.TLSMode != TLSBuiltin {
			t.Fatalf("an invalid change was saved: %+v", saved)
		}
	})

	t.Run("a mode change is saved for the next start and warns about devices", func(t *testing.T) {
		form := url.Values{"tls_mode": {"http-private"}, "public_origin": {"http://127.0.0.1:4097"}, "listen": {"127.0.0.1:4097"}}
		page := f.post(t, f.owner, "/settings/network", form)
		if page.status != http.StatusOK {
			t.Fatalf("status = %d", page.status)
		}
		for _, want := range []string{"restart", "confirm"} {
			if !strings.Contains(strings.ToLower(page.body), want) {
				t.Errorf("response does not mention %q", want)
			}
		}
		saved, _, err := LoadNetworkConfig(f.configPath)
		if err != nil || saved.TLSMode != TLSHTTPPrivate || saved.PublicOrigin != "http://127.0.0.1:4097" {
			t.Fatalf("saved %+v, %v", saved, err)
		}
		if f.h.networkMode() != TLSBuiltin {
			t.Fatal("the running Hub switched modes before a restart")
		}
	})

	t.Run("renewal issues a new certificate from the same CA", func(t *testing.T) {
		before := f.h.network.Certs.Info()
		time.Sleep(10 * time.Millisecond)
		page := f.post(t, f.owner, "/settings/network/renew", url.Values{})
		if page.status != http.StatusOK || !strings.Contains(page.body, "renewed") {
			t.Fatalf("renew status = %d", page.status)
		}
		after := f.h.network.Certs.Info()
		if after.Fingerprint == before.Fingerprint || after.CAFingerprint != before.CAFingerprint {
			t.Fatal("renewal did not replace the server certificate while keeping the CA")
		}
	})
}

func TestCADownloadIsPublicAndHasNoKey(t *testing.T) {
	h, origin, _ := startDirectHub(t, TLSBuiltin)
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, Transport: hubtrust.TransportFor(origin, h.network.Certs.(*BuiltinCerts).CA()), Timeout: 5 * time.Second}
	resp, err := client.Get(origin + "/network/ca.pem")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	body := string(raw)
	if resp.StatusCode != http.StatusOK || strings.Contains(body, "PRIVATE KEY") {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	block, _ := pem.Decode([]byte(body))
	if block == nil {
		t.Fatal("not PEM")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil || !cert.Equal(h.network.Certs.(*BuiltinCerts).CA()) {
		t.Fatalf("downloaded certificate is not the Hub CA: %v", err)
	}
	if !strings.Contains(resp.Header.Get("Content-Disposition"), "attachment") {
		t.Fatalf("Content-Disposition = %q", resp.Header.Get("Content-Disposition"))
	}
}

func TestConnectYourTerminal(t *testing.T) {
	f := newNetworkHub(t)
	fingerprint := hubtrust.Fingerprint(f.h.network.Certs.(*BuiltinCerts).CA())
	wantCommand := hubtrust.ConnectCommand(f.origin, fingerprint)
	wantCode := hubtrust.EncodeConnectCode(f.origin, fingerprint)
	if origin, fp, err := hubtrust.DecodeConnectCode(wantCode); err != nil || origin != f.origin || fp != fingerprint {
		t.Fatalf("the Hub's code does not decode to its address and CA: %q %q %v", origin, fp, err)
	}

	t.Run("Settings shows the command and code", func(t *testing.T) {
		page := f.get(t, f.owner, "/settings", "HX-Request", "true")
		if !strings.Contains(page.body, wantCommand) || !strings.Contains(page.body, wantCode) {
			t.Fatal("Settings does not show the connect command and code")
		}
		data := f.get(t, f.owner, "/settings", "Accept", "application/json")
		var payload struct{ Network networkView }
		if err := json.Unmarshal([]byte(data.body), &payload); err != nil || payload.Network.ConnectCode != wantCode {
			t.Fatalf("payload connect code = %q, %v", payload.Network.ConnectCode, err)
		}
	})

	t.Run("the invite page shows them to a new member", func(t *testing.T) {
		link := f.post(t, f.owner, "/access/members/invite", url.Values{})
		secret := regexpFind(link.body, `/join/([A-Za-z0-9_-]+)`)
		page := f.do(t, directBrowser(t, f.transport), http.MethodGet, "/join/"+secret, nil, "")
		if page.status != http.StatusOK || !strings.Contains(page.body, "Connect your terminal") ||
			!strings.Contains(page.body, wantCommand) || !strings.Contains(page.body, wantCode) {
			t.Fatalf("invite page status %d does not show the connect box", page.status)
		}
		if strings.Contains(page.body, "<script>") {
			t.Fatal("the invite page grew an inline script")
		}
	})
}

func TestConnectDetailsWithoutBuiltinCA(t *testing.T) {
	f := newPasswordHub(t)
	command, code := f.h.connectDetails()
	if command != "muxd setup "+f.origin {
		t.Fatalf("command = %q", command)
	}
	if _, fp, err := hubtrust.DecodeConnectCode(code); err != nil || fp != "" {
		t.Fatalf("a Hub without its own CA put a fingerprint in the code: %q %v", fp, err)
	}
}
