// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/batalabs/muxd/internal/config"
)

// TLSMode selects how the shared Hub's traffic is encrypted.
type TLSMode string

const (
	// TLSProxy serves plain HTTP on loopback behind the owner's HTTPS reverse
	// proxy. It is what an environment-only setup has always done.
	TLSProxy TLSMode = "proxy"
	// TLSBuiltin serves HTTPS with a certificate from the Hub's own private CA.
	TLSBuiltin TLSMode = "builtin"
	// TLSFiles serves HTTPS with a certificate and key the owner supplies.
	TLSFiles TLSMode = "files"
	// TLSHTTPPrivate serves plain HTTP on private addresses only. The network
	// (a VPN such as Tailscale, or a trusted LAN) is the only protection.
	TLSHTTPPrivate TLSMode = "http-private"
)

// Direct reports whether the Hub accepts connections from other computers
// itself, instead of through a reverse proxy on loopback.
func (m TLSMode) Direct() bool { return m == TLSBuiltin || m == TLSFiles || m == TLSHTTPPrivate }

// ServesTLS reports whether the Hub's own listener speaks HTTPS.
func (m TLSMode) ServesTLS() bool { return m == TLSBuiltin || m == TLSFiles }

// NetworkConfigFile is the name of the shared Hub's network settings file in
// the muxd config directory.
const NetworkConfigFile = "hub-network.json"

// NetworkConfig is the shared Hub's network configuration. It is stored in
// NetworkConfigFile, and each field can be overridden by an environment
// variable (see ResolveNetwork).
type NetworkConfig struct {
	TLSMode      TLSMode  `json:"tls_mode,omitempty"`
	PublicOrigin string   `json:"public_origin,omitempty"`
	Listen       string   `json:"listen,omitempty"`
	Addresses    []string `json:"addresses,omitempty"`
	CertFile     string   `json:"cert_file,omitempty"`
	KeyFile      string   `json:"key_file,omitempty"`
	// LocalWorker runs a worker inside the Hub process. The Hub reaches it
	// over loopback, so its traffic never leaves this computer.
	LocalWorker          bool   `json:"local_worker,omitempty"`
	LocalWorkerWorkspace string `json:"local_worker_workspace,omitempty"`
}

// NetworkConfigPath returns where the shared Hub keeps its network settings.
func NetworkConfigPath() string {
	dir := config.ConfigDir()
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, NetworkConfigFile)
}

// LoadNetworkConfig reads the settings file. A missing file is not an error:
// found is false and the Hub falls back to environment variables alone.
func LoadNetworkConfig(path string) (cfg NetworkConfig, found bool, err error) {
	if path == "" {
		return cfg, false, nil
	}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return cfg, false, nil
	}
	if err != nil {
		return cfg, false, fmt.Errorf("reading %s: %w", path, err)
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return cfg, false, fmt.Errorf("reading %s: %w", path, err)
	}
	return cfg, true, nil
}

// SaveNetworkConfig writes the settings file atomically with mode 0600.
func SaveNetworkConfig(path string, cfg NetworkConfig) error {
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("encoding Hub network settings: %w", err)
	}
	return writePrivateFile(path, append(raw, '\n'))
}

// writePrivateFile replaces path with data, readable only by this account.
func writePrivateFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("creating %s: %w", dir, err)
	}
	file, err := os.CreateTemp(dir, ".muxd-*")
	if err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	defer os.Remove(file.Name())
	if err := file.Chmod(0o600); err != nil && !errors.Is(err, errors.ErrUnsupported) {
		_ = file.Close()
		return fmt.Errorf("writing %s: %w", path, err)
	}
	_, writeErr := file.Write(data)
	if err := errors.Join(writeErr, file.Sync(), file.Close()); err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	if err := os.Rename(file.Name(), path); err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	return nil
}

const defaultSharedHubPort = 4097

// ResolveNetwork applies environment overrides to the settings file and
// checks the result. With no file and no new variables it returns proxy mode
// on 127.0.0.1:MUXD_HUB_PORT, exactly as environment-only setups always ran.
//
// A listen address without a mode selects builtin; cert and key paths
// without a mode select files.
func ResolveNetwork(file NetworkConfig, getenv func(string) string) (NetworkConfig, error) {
	cfg := file
	cfg.Addresses = append([]string(nil), file.Addresses...)
	env := func(name string) string { return strings.TrimSpace(getenv(name)) }
	if v := env("MUXD_HUB_TLS"); v != "" {
		cfg.TLSMode = TLSMode(strings.ToLower(v))
	}
	for name, field := range map[string]*string{
		"MUXD_HUB_PUBLIC_ORIGIN": &cfg.PublicOrigin, "MUXD_HUB_LISTEN": &cfg.Listen,
		"MUXD_HUB_TLS_CERT": &cfg.CertFile, "MUXD_HUB_TLS_KEY": &cfg.KeyFile,
	} {
		if v := env(name); v != "" {
			*field = v
		}
	}
	if v := env("MUXD_HUB_ADDRESSES"); v != "" {
		cfg.Addresses = nil
		for _, part := range strings.Split(v, ",") {
			if part = strings.TrimSpace(part); part != "" {
				cfg.Addresses = append(cfg.Addresses, part)
			}
		}
	}
	if len(cfg.Addresses) == 0 {
		cfg.Addresses = nil
	}
	if cfg.TLSMode == "" {
		switch {
		case cfg.Listen != "":
			cfg.TLSMode = TLSBuiltin
		case cfg.CertFile != "" || cfg.KeyFile != "":
			cfg.TLSMode = TLSFiles
		default:
			cfg.TLSMode = TLSProxy
		}
	}
	switch cfg.TLSMode {
	case TLSProxy, TLSBuiltin, TLSFiles, TLSHTTPPrivate:
	default:
		return cfg, fmt.Errorf("MUXD_HUB_TLS must be builtin, files, proxy or http-private, got %q", cfg.TLSMode)
	}
	if cfg.PublicOrigin == "" {
		return cfg, errors.New("muxd hub needs MUXD_HUB_PUBLIC_ORIGIN, the address people use to reach this Hub")
	}
	origin, err := parseHubOrigin(cfg.PublicOrigin, cfg.TLSMode)
	if err != nil {
		return cfg, err
	}
	cfg.PublicOrigin = strings.TrimRight(cfg.PublicOrigin, "/")
	if cfg.Listen == "" {
		cfg.Listen, err = defaultListen(cfg.TLSMode, origin, env("MUXD_HUB_PORT"))
		if err != nil {
			return cfg, err
		}
	}
	host, _, err := splitListen(cfg.Listen)
	if err != nil {
		return cfg, err
	}
	switch cfg.TLSMode {
	case TLSProxy:
		if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
			return cfg, errors.New("behind a reverse proxy the Hub listens on loopback only; set MUXD_HUB_TLS=builtin or files to accept other computers directly")
		}
	case TLSFiles:
		var missing []string
		if cfg.CertFile == "" {
			missing = append(missing, "MUXD_HUB_TLS_CERT")
		}
		if cfg.KeyFile == "" {
			missing = append(missing, "MUXD_HUB_TLS_KEY")
		}
		if len(missing) != 0 {
			return cfg, fmt.Errorf("TLS mode files needs %s, the certificate and key file paths", strings.Join(missing, " and "))
		}
	case TLSHTTPPrivate:
		if !allowedPlainHTTPAddress(host) {
			return cfg, fmt.Errorf("plain HTTP is allowed only on a private address (loopback, 10/8, 172.16/12, 192.168/16, Tailscale 100.64/10, fc00::/7 or link-local); %q is not one. Set the listen address to this computer's LAN or VPN IP", host)
		}
		if ip := net.ParseIP(origin.Hostname()); ip != nil && !allowedPlainHTTPAddress(origin.Hostname()) {
			return cfg, fmt.Errorf("plain HTTP is allowed only on a private address; the public address %s is not one", cfg.PublicOrigin)
		}
	}
	return cfg, nil
}

func parseHubOrigin(raw string, mode TLSMode) (*url.URL, error) {
	u, err := url.Parse(raw)
	scheme := "https"
	if mode == TLSHTTPPrivate {
		scheme = "http"
	}
	if err != nil || u.Scheme != scheme || u.Hostname() == "" || u.User != nil || u.RawQuery != "" ||
		u.ForceQuery || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return nil, fmt.Errorf("MUXD_HUB_PUBLIC_ORIGIN must be a %s:// origin such as %s://192.168.1.10:4097 for TLS mode %s, got %q", scheme, scheme, mode, raw)
	}
	return u, nil
}

func defaultListen(mode TLSMode, origin *url.URL, rawPort string) (string, error) {
	if mode == TLSProxy {
		port := defaultSharedHubPort
		if rawPort != "" {
			number, err := strconv.Atoi(rawPort)
			if err != nil || number < 1 || number > 65535 {
				return "", fmt.Errorf("MUXD_HUB_PORT must be a port number from 1 to 65535, got %q", rawPort)
			}
			port = number
		}
		return net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), nil
	}
	port := origin.Port()
	if port == "" {
		port = "443"
		if origin.Scheme == "http" {
			port = "80"
		}
	}
	if rawPort != "" {
		port = rawPort
	}
	host := "0.0.0.0"
	if ip := net.ParseIP(origin.Hostname()); ip != nil {
		host = ip.String()
	}
	return net.JoinHostPort(host, port), nil
}

// splitListen checks a host:port listen address.
func splitListen(listen string) (string, int, error) {
	host, rawPort, err := net.SplitHostPort(listen)
	port, portErr := strconv.Atoi(rawPort)
	if err != nil || portErr != nil || port < 1 || port > 65535 {
		return "", 0, fmt.Errorf("the listen address (MUXD_HUB_LISTEN) must be host:port, such as 0.0.0.0:4097 or 100.64.0.7:4097, got %q", listen)
	}
	return host, port, nil
}

var plainHTTPRanges = []netip.Prefix{
	netip.MustParsePrefix("127.0.0.0/8"),
	netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.168.0.0/16"),
	netip.MustParsePrefix("100.64.0.0/10"), // CGNAT, used by Tailscale
	netip.MustParsePrefix("169.254.0.0/16"),
	netip.MustParsePrefix("::1/128"),
	netip.MustParsePrefix("fc00::/7"),
	netip.MustParsePrefix("fe80::/10"),
}

// allowedPlainHTTPAddress reports whether addr is an IP literal on a network
// that does not reach the internet directly. Unspecified addresses (0.0.0.0,
// ::) bind every interface, including public ones, so they are refused.
func allowedPlainHTTPAddress(addr string) bool {
	ip, err := netip.ParseAddr(strings.Trim(addr, "[]"))
	if err != nil {
		return false
	}
	ip = ip.Unmap().WithZone("")
	for _, prefix := range plainHTTPRanges {
		if prefix.Contains(ip) {
			return true
		}
	}
	return false
}

// SANs lists the names the Hub's certificate must cover: the public origin's
// host and every extra address, lowercased and without duplicates.
func (c NetworkConfig) SANs() []string {
	var names []string
	seen := map[string]bool{}
	add := func(name string) {
		name = strings.ToLower(strings.Trim(strings.TrimSpace(name), "[]"))
		if name != "" && !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}
	if u, err := url.Parse(c.PublicOrigin); err == nil {
		add(u.Hostname())
	}
	for _, address := range c.Addresses {
		add(address)
	}
	return names
}

// PrivateAddress reports whether addr is an IP on a private network: the
// addresses plain-HTTP mode may use.
func PrivateAddress(addr string) bool { return allowedPlainHTTPAddress(addr) }
