// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package roles

import (
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/batalabs/muxd/internal/config"
	"github.com/batalabs/muxd/internal/hub"
)

var oidcSettingNames = []string{"MUXD_HUB_OIDC_ISSUER", "MUXD_HUB_OIDC_CLIENT_ID", "MUXD_HUB_OIDC_OWNER_SUBJECT"}

// sharedHubConfig reads the shared Hub's settings from its network file and
// environment variables.
func sharedHubConfig() (sharedHubSettings, error) {
	return sharedHubConfigFrom(hub.NetworkConfigPath(), os.Getenv)
}

// sharedHubConfigFrom resolves the network settings (see hub.ResolveNetwork)
// and the sign-in mode. Any OIDC setting selects OpenID Connect, and then
// every required one must be present; otherwise the Hub uses password
// accounts. Missing settings are named in the error.
func sharedHubConfigFrom(path string, getenv func(string) string) (sharedHubSettings, error) {
	settings := sharedHubSettings{configPath: path}
	file, _, err := hub.LoadNetworkConfig(path)
	if err != nil {
		return settings, fmt.Errorf("%w; fix the file or run muxd hub setup again", err)
	}
	values := make(map[string]string, len(oidcSettingNames))
	useOIDC := strings.TrimSpace(getenv("MUXD_HUB_OIDC_CLIENT_SECRET")) != ""
	for _, name := range oidcSettingNames {
		values[name] = strings.TrimSpace(getenv(name))
		useOIDC = useOIDC || values[name] != ""
	}
	var missing []string
	if file.PublicOrigin == "" && strings.TrimSpace(getenv("MUXD_HUB_PUBLIC_ORIGIN")) == "" {
		missing = append(missing, "MUXD_HUB_PUBLIC_ORIGIN")
	}
	if useOIDC {
		for _, name := range oidcSettingNames {
			if values[name] == "" {
				missing = append(missing, name)
			}
		}
	}
	if len(missing) != 0 {
		return settings, fmt.Errorf("muxd hub needs %s; run muxd hub setup, or set them in this terminal and start again (see muxd hub --help). For a Hub and worker on this computer, use muxd start", strings.Join(missing, ", "))
	}
	settings.network, err = hub.ResolveNetwork(file, getenv)
	if err != nil {
		return settings, err
	}
	settings.origin = settings.network.PublicOrigin
	if useOIDC {
		settings.oidc = &hub.AccountConfig{
			Origin: settings.origin, Issuer: values["MUXD_HUB_OIDC_ISSUER"], ClientID: values["MUXD_HUB_OIDC_CLIENT_ID"],
			OwnerSubject: values["MUXD_HUB_OIDC_OWNER_SUBJECT"], ClientSecret: getenv("MUXD_HUB_OIDC_CLIENT_SECRET"),
		}
	}
	return settings, nil
}

func splitHubListen(listen string) (string, int, error) {
	host, raw, err := net.SplitHostPort(listen)
	port, portErr := strconv.Atoi(raw)
	if err != nil || portErr != nil {
		return "", 0, fmt.Errorf("invalid Hub listen address %q", listen)
	}
	return host, port, nil
}

// hubTLSDir is where the built-in CA and the Hub's certificate live.
func hubTLSDir() (string, error) {
	dir, err := config.DataDir()
	if err != nil {
		return "", fmt.Errorf("finding data directory: %w", err)
	}
	return filepath.Join(dir, hub.TLSDir), nil
}

// openHubNetwork prepares the certificate for the TLS mode and tells the
// owner what devices will see: the fingerprint to confirm, or a warning for
// plain HTTP.
func openHubNetwork(settings sharedHubSettings, out io.Writer) (hub.Network, error) {
	network := hub.Network{Config: settings.network, ConfigPath: settings.configPath}
	switch settings.network.TLSMode {
	case hub.TLSBuiltin:
		dir, err := hubTLSDir()
		if err != nil {
			return network, err
		}
		certs, err := hub.OpenBuiltinCerts(dir, settings.network.SANs())
		if err != nil {
			return network, err
		}
		network.Certs = certs
	case hub.TLSFiles:
		certs, err := hub.OpenFileCerts(settings.network.CertFile, settings.network.KeyFile)
		if err != nil {
			return network, err
		}
		network.Certs = certs
	case hub.TLSHTTPPrivate:
		fmt.Fprintln(out, plainHTTPWarning(settings.network))
	}
	return network, nil
}

func plainHTTPWarning(cfg hub.NetworkConfig) string {
	line := strings.Repeat("!", 72)
	return strings.Join([]string{
		line,
		"WARNING: this Hub serves plain HTTP on " + cfg.Listen + " (TLS mode http-private).",
		"Passwords, sign-in cookies and session content cross the network unencrypted.",
		"The VPN's or LAN's own encryption is the only protection. Anyone who can",
		"reach " + cfg.Listen + " on that network can read and change the traffic.",
		"Use built-in TLS (muxd hub setup) unless every device reaches it over a VPN.",
		line,
	}, "\n")
}

// errNoLocalWorkerWorkspace explains a same-machine worker with nowhere to run.
var errNoLocalWorkerWorkspace = errors.New("the worker on this machine needs a project directory; run muxd hub setup again")
