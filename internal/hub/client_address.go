// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"net"
	"net/http"
	"strings"
)

// clientKey names the client a request came from, for per-client limits.
//
// A shared Hub listens only on loopback behind its HTTPS reverse proxy (see
// validRequest), so the peer is always the proxy. The proxy adds the address
// it accepted the connection from as the last X-Forwarded-For entry (Caddy
// replaces the header, nginx's $proxy_add_x_forwarded_for appends); earlier
// entries come from the client and are ignored. The header is trusted only
// from a loopback peer. IPv6 clients are grouped by /64, the block one
// subscriber usually holds. Without a usable header the key is the peer.
//
// A direct Hub (see TLSMode.Direct) has no proxy, so trustProxy is false and
// the peer address is the client's own.
func clientKey(r *http.Request, trustProxy bool) string {
	peer, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		peer = r.RemoteAddr
	}
	peerIP := net.ParseIP(peer)
	if peerIP == nil {
		return peer
	}
	if trustProxy && peerIP.IsLoopback() {
		if values := r.Header.Values("X-Forwarded-For"); len(values) > 0 {
			last := values[len(values)-1]
			if i := strings.LastIndexByte(last, ','); i >= 0 {
				last = last[i+1:]
			}
			if ip := net.ParseIP(strings.TrimSpace(last)); ip != nil {
				return addressKey(ip)
			}
		}
	}
	return addressKey(peerIP)
}

func addressKey(ip net.IP) string {
	if v4 := ip.To4(); v4 != nil {
		return v4.String()
	}
	prefix := net.IPNet{IP: ip.Mask(net.CIDRMask(64, 128)), Mask: net.CIDRMask(64, 128)}
	return prefix.String()
}
