// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
)

// Network is how a shared Hub accepts connections: its resolved network
// settings and, for the HTTPS modes, where its certificate comes from.
type Network struct {
	Config NetworkConfig
	Certs  CertSource // set for TLSBuiltin and TLSFiles
	// ConfigPath is the settings file the Settings page saves changes to.
	ConfigPath string
}

// SetNetwork records how the Hub is reached. Call it before enabling
// accounts so sign-in checks match the TLS mode.
func (h *Hub) SetNetwork(n Network) {
	h.network = n
}

func (h *Hub) networkMode() TLSMode {
	if h.network.Config.TLSMode == "" {
		return TLSProxy
	}
	return h.network.Config.TLSMode
}

// checkAccountOrigin validates the public origin for the Hub's TLS mode: an
// http:// origin only in http-private mode, https:// otherwise.
func (h *Hub) checkAccountOrigin(origin string) (*url.URL, error) {
	parsed, err := url.Parse(origin)
	want := "https"
	if h.networkMode() == TLSHTTPPrivate {
		want = "http"
	}
	if err != nil || parsed.Scheme != want || parsed.Hostname() == "" || parsed.User != nil ||
		parsed.Fragment != "" || parsed.RawQuery != "" || parsed.ForceQuery || (parsed.Path != "" && parsed.Path != "/") {
		if want == "http" {
			return nil, errors.New("Hub origin must be an http:// origin in plain HTTP mode")
		}
		return nil, errors.New("Hub origin must be an HTTPS origin")
	}
	return parsed, nil
}

// bindForMode keeps a proxied Hub on loopback; a direct Hub binds the
// address runHub chose from its listen setting.
func (h *Hub) bindForMode() {
	if !h.networkMode().Direct() {
		h.SetBindAddress("127.0.0.1")
	}
}

// validRequest accepts requests addressed to the Hub's public host that
// arrived the way the TLS mode expects.
func (a *hubAccounts) validRequest(r *http.Request) bool {
	if fromLocalWorkerListener(r) {
		// The same-machine worker's loopback listener serves worker routes only.
		return true
	}
	if !strings.EqualFold(r.Host, a.host) {
		return false
	}
	switch a.mode {
	case TLSBuiltin, TLSFiles:
		// The Hub terminates TLS itself; a forwarded header proves nothing.
		return r.TLS != nil
	case TLSHTTPPrivate:
		// Plain HTTP on private addresses only, checked at startup.
		return true
	}
	if r.TLS != nil {
		return true
	}
	// The listener is restricted to loopback. The proxy must overwrite this header.
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	return err == nil && net.ParseIP(host).IsLoopback() && r.Header.Get("X-Forwarded-Proto") == "https"
}

// trustsForwardedFor reports whether X-Forwarded-For comes from the Hub's
// own reverse proxy. A direct Hub sees each client's real address.
func (a *hubAccounts) trustsForwardedFor() bool { return !a.mode.Direct() }

// cookieName maps a cookie to its name for the mode. Browsers accept the
// __Host- prefix only with Secure, which plain HTTP cannot set.
func (a *hubAccounts) cookieName(name string) string {
	if a.mode == TLSHTTPPrivate {
		return strings.TrimPrefix(name, "__Host-")
	}
	return name
}

// setCookie sets an account cookie: __Host-, Secure, HttpOnly and
// SameSite=Lax, except in http-private mode, which drops the prefix and
// Secure because the browser would otherwise discard the cookie.
func (a *hubAccounts) setCookie(w http.ResponseWriter, name, value string, age int) {
	http.SetCookie(w, &http.Cookie{
		Name: a.cookieName(name), Value: value, Path: "/", Secure: a.mode != TLSHTTPPrivate, HttpOnly: true,
		SameSite: http.SameSiteLaxMode, MaxAge: age,
	})
}

// cookie reads an account cookie under the mode's name.
func (a *hubAccounts) cookie(r *http.Request, name string) (string, error) {
	c, err := r.Cookie(a.cookieName(name))
	if err != nil {
		return "", err
	}
	return c.Value, nil
}
