// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tools

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
)

// allowPrivateNetwork lets tests reach httptest servers on loopback. Nothing
// outside tests sets it, so web_fetch blocks local and private destinations.
// http_request does not use this guard: it asks before it runs (except in
// full-auto, where bash can reach local addresses anyway), and calling a
// local dev server is a common reason to use it.
var allowPrivateNetwork atomic.Bool

// PrivateAddressError reports a request to a loopback, link-local, private or
// otherwise internal network address.
type PrivateAddressError struct {
	Host string
}

func (e *PrivateAddressError) Error() string {
	return fmt.Sprintf("muxd does not fetch private or local network addresses (%s)", e.Host)
}

var blockedPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),     // "this network"; 0.x reaches localhost on Linux
	netip.MustParsePrefix("100.64.0.0/10"), // carrier-grade NAT (RFC 6598)
	netip.MustParsePrefix("fec0::/10"),     // deprecated IPv6 site-local
}

// isPrivateAddr reports whether ip is loopback, link-local (including the
// 169.254.169.254 cloud metadata endpoint), private (RFC 1918, fc00::/7),
// unspecified, multicast or carrier-grade NAT.
func isPrivateAddr(ip netip.Addr) bool {
	ip = ip.Unmap().WithZone("")
	if ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsInterfaceLocalMulticast() || ip.IsMulticast() || ip.IsPrivate() || ip.IsUnspecified() {
		return true
	}
	for _, p := range blockedPrefixes {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

// guardDial is a net.Dialer Control hook. It sees the resolved IP of every
// connection, so DNS rebinding and redirects cannot reach internal hosts.
func guardDial(_, address string, _ syscall.RawConn) error {
	if allowPrivateNetwork.Load() {
		return nil
	}
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return fmt.Errorf("parsing dial address %q: %w", address, err)
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return fmt.Errorf("parsing dial address %q: %w", address, err)
	}
	if isPrivateAddr(ip) {
		return &PrivateAddressError{Host: host}
	}
	return nil
}

// checkPublicURL rejects a URL whose host is a literal internal address or a
// localhost name before any request is made, so the error names the host as
// the model wrote it. guardDial remains the authoritative check.
func checkPublicURL(rawURL string) error {
	if allowPrivateNetwork.Load() {
		return nil
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil // http.NewRequest reports the parse error
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return &PrivateAddressError{Host: u.Hostname()}
	}
	if ip, err := netip.ParseAddr(host); err == nil && isPrivateAddr(ip) {
		return &PrivateAddressError{Host: u.Hostname()}
	}
	return nil
}

// publicTransport dials only public addresses. It ignores proxy environment
// variables: a proxy would make the dial check see the proxy instead of the
// destination.
var publicTransport = &http.Transport{
	DialContext: (&net.Dialer{
		Timeout:   30 * time.Second,
		KeepAlive: 30 * time.Second,
		Control:   guardDial,
	}).DialContext,
	ForceAttemptHTTP2:     true,
	MaxIdleConns:          10,
	IdleConnTimeout:       90 * time.Second,
	TLSHandshakeTimeout:   10 * time.Second,
	ExpectContinueTimeout: time.Second,
}

// fetchError reports a failed request. A blocked destination is returned on
// its own, without the surrounding URL and dial noise.
func fetchError(prefix string, err error) error {
	var pe *PrivateAddressError
	if errors.As(err, &pe) {
		return pe
	}
	return fmt.Errorf("%s: %w", prefix, err)
}
