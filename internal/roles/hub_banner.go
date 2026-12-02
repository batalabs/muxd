// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package roles

import (
	"fmt"
	"io"
	"strings"

	"github.com/batalabs/muxd/internal/cliui"
	"github.com/batalabs/muxd/internal/hub"
	"github.com/batalabs/muxd/internal/hubtrust"
)

// hubBanner is what the shared Hub prints once it is serving: where people
// reach it, how devices trust it, and what to do on first start.
type hubBanner struct {
	version     string
	address     string // public address people open
	listen      string // scheme://host:port the Hub listens on
	mode        hub.TLSMode
	certNames   []string
	certExpires string
	fingerprint string // CA fingerprint devices pin; empty for public certificates
	connectCode string
	worker      string // "name · project", or why it did not start
	workerOK    bool
	setupCode   string // one-time owner setup code, on first start only
	service     bool   // started by systemd, not in a terminal
}

// newHubBanner fills the parts of the banner known once the network is open.
func newHubBanner(version string, settings sharedHubSettings, network hub.Network) hubBanner {
	b := hubBanner{version: version, address: settings.origin, mode: settings.network.TLSMode}
	scheme := "http"
	if settings.network.TLSMode.ServesTLS() {
		scheme = "https"
	}
	b.listen = scheme + "://" + settings.network.Listen
	if network.Certs != nil {
		info := network.Certs.Info()
		b.certNames = info.SANs
		b.certExpires = info.NotAfter.Local().Format("Jan 2 2006")
		if settings.network.TLSMode == hub.TLSBuiltin {
			b.fingerprint = info.CAFingerprint
		}
	}
	if settings.origin != "" {
		b.connectCode = hubtrust.EncodeConnectCode(settings.origin, b.fingerprint)
	}
	return b
}

var tlsModeSummary = map[hub.TLSMode]string{
	hub.TLSBuiltin:     "HTTPS, built-in certificate",
	hub.TLSFiles:       "HTTPS, your certificate files",
	hub.TLSProxy:       "behind your HTTPS reverse proxy",
	hub.TLSHTTPPrivate: "plain HTTP, no encryption of its own",
}

// print writes the banner. Labels line up in one column; values that people
// copy (address, fingerprint, connect code, setup code) stand out.
func (b hubBanner) print(out io.Writer) {
	t := cliui.New(out)
	row := func(label, value string) {
		fmt.Fprintf(out, "  %s %s\n", t.Muted.Render(fmt.Sprintf("%-13s", label)), value)
	}
	fmt.Fprintf(out, "\n  %s %s  %s\n\n", t.Mark.Render("✻"), t.Title.Render("muxd hub"), t.Muted.Render(b.version))
	row("Address", t.Strong.Render(b.address))
	security := tlsModeSummary[b.mode]
	if b.mode == hub.TLSHTTPPrivate {
		security = t.Warn.Render(security)
	}
	row("Security", security)
	if len(b.certNames) > 0 {
		row("Certificate", fmt.Sprintf("covers %s, valid until %s (renews itself)", strings.Join(b.certNames, ", "), b.certExpires))
	}
	if b.fingerprint != "" {
		row("Fingerprint", t.Accent.Render(b.fingerprint))
	}
	row("Listening on", b.listen)
	if b.worker != "" {
		worker := b.worker
		if !b.workerOK {
			worker = t.Warn.Render(worker)
		}
		row("Worker", worker)
	}
	if b.connectCode != "" {
		fmt.Fprintf(out, "\n  %s\n", t.Title.Render("Connect a device"))
		fmt.Fprintf(out, "  %s\n", t.Muted.Render("Run muxd on it, choose Connect to a Hub and paste this code:"))
		fmt.Fprintf(out, "  %s\n", t.Accent.Render(b.connectCode))
	}
	if b.setupCode != "" {
		fmt.Fprintf(out, "\n  %s\n", t.Warn.Render("First start: create the owner account"))
		fmt.Fprintf(out, "  Open %s/setup and enter this setup code: %s\n", strings.TrimRight(b.address, "/"), t.Warn.Render(b.setupCode))
	}
	footer := "Running in this terminal. Ctrl+C stops the Hub and its worker."
	if b.service {
		footer = "Running as the " + hubServiceName + " service. Stop it with: muxd hub service uninstall"
	}
	fmt.Fprintf(out, "\n  %s\n\n", t.Muted.Render(footer))
}
