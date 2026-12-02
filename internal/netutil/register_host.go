// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package netutil

import (
	"net"
	"net/url"
	"strings"
	"time"
)

// PickRegistrationHost returns the IP address to register with the hub so other
// machines can reach this daemon. When bindAddr is 0.0.0.0, it prefers a LAN
// address on the same subnet as hubURL and skips common virtual interfaces
// (Hyper-V, Docker, WSL, link-local).
func PickRegistrationHost(bindAddr, hubURL string) string {
	if bindAddr != "" && bindAddr != "0.0.0.0" {
		return bindAddr
	}

	ips := GetLocalIPs()
	if len(ips) == 0 {
		return "localhost"
	}

	hubHost, hubPort := hubHostPort(hubURL)

	var candidates []string
	for _, ip := range ips {
		if isLikelyVirtual(ip) {
			continue
		}
		if hubHost != "" && !sameIPv4Prefix(ip, hubHost) {
			continue
		}
		candidates = append(candidates, ip)
	}
	if len(candidates) == 0 {
		for _, ip := range ips {
			if !isLikelyVirtual(ip) {
				candidates = append(candidates, ip)
			}
		}
	}
	if len(candidates) == 0 {
		candidates = ips
	}

	// Prefer a local IP that can actually open a TCP connection to the hub
	// (avoids registering a dead secondary NIC like Ethernet with no traffic).
	if hubHost != "" {
		for _, ip := range candidates {
			if canReachFromIP(ip, hubHost, hubPort) {
				return ip
			}
		}
	}

	for _, prefix := range []string{"192.168.", "10."} {
		for _, ip := range candidates {
			if strings.HasPrefix(ip, prefix) {
				return ip
			}
		}
	}
	return candidates[0]
}

func hubHostPort(hubURL string) (host, port string) {
	port = "4097"
	host = hostFromURL(hubURL)
	raw := strings.TrimSpace(hubURL)
	if raw == "" {
		return host, port
	}
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	if u, err := url.Parse(raw); err == nil && u.Port() != "" {
		port = u.Port()
	}
	return host, port
}

func canReachFromIP(localIP, hubHost, hubPort string) bool {
	ip := net.ParseIP(localIP)
	if ip == nil || hubHost == "" {
		return false
	}
	dialer := net.Dialer{
		Timeout:   2 * time.Second,
		LocalAddr: &net.TCPAddr{IP: ip},
	}
	conn, err := dialer.Dial("tcp", net.JoinHostPort(hubHost, hubPort))
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

func hostFromURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	host := u.Hostname()
	if host == "" || host == "localhost" || host == "127.0.0.1" {
		return ""
	}
	return host
}

// sameIPv4Prefix compares the first three octets (typical /24 LAN).
func sameIPv4Prefix(a, b string) bool {
	pa := strings.Split(a, ".")
	pb := strings.Split(b, ".")
	if len(pa) < 3 || len(pb) < 3 {
		return a == b
	}
	return pa[0] == pb[0] && pa[1] == pb[1] && pa[2] == pb[2]
}

func isLikelyVirtual(ip string) bool {
	if strings.HasPrefix(ip, "169.254.") {
		return true
	}
	// Docker, Hyper-V Default Switch, WSL, and similar overlays.
	if strings.HasPrefix(ip, "172.") {
		parts := strings.Split(ip, ".")
		if len(parts) >= 2 {
			switch parts[1] {
			case "17", "18", "19", "20", "21", "22", "23", "24", "25", "26", "27", "28", "29", "30", "31":
				return true
			}
		}
	}
	return false
}

// HostFromHubURL is exported for tests; returns the hub hostname or "".
func HostFromHubURL(hubURL string) string {
	return hostFromURL(hubURL)
}
