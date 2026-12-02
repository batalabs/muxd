// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"net/http"
	"os"
	"strings"

	"github.com/batalabs/muxd/internal/hubtrust"
)

// networkView is the Settings page's Network section. Only the owner and
// admins see it (Settings is an administrator page).
type networkView struct {
	Mode, ModeLabel, PublicOrigin, Listen string
	Addresses, CertFile, KeyFile          string
	Subject, Issuer, Expires              string
	SANs                                  []string
	// Fingerprint is what devices confirm: the CA, or the top of the chain.
	Fingerprint string
	CADownload  bool
	// LocalWorker is "Online", "Offline" or "Off".
	LocalWorker, LocalWorkspace string
	ConfigPath                  string
	// Overridden lists environment variables that take precedence over the
	// settings file on the next start.
	Overridden              []string
	Notice, Warning, Failed string
	Modes                   []networkModeOption
	// ConnectCommand and ConnectCode connect a new terminal to this Hub.
	ConnectCommand, ConnectCode string
}

// connectDetails is how a terminal connects to this Hub: a muxd setup
// command and a connect code carrying the public address and, for the
// built-in CA, the fingerprint to pin. With a publicly trusted certificate
// the address is enough.
func (h *Hub) connectDetails() (command, code string) {
	if h.accounts == nil {
		return "", ""
	}
	fingerprint := h.connectFingerprint()
	return hubtrust.ConnectCommand(h.accounts.origin, fingerprint), hubtrust.EncodeConnectCode(h.accounts.origin, fingerprint)
}

// connectFingerprint is the CA fingerprint terminals pin, or empty when the
// Hub has none to pin: plain HTTP, or a publicly trusted certificate.
func (h *Hub) connectFingerprint() string {
	if certs, ok := h.network.Certs.(*BuiltinCerts); ok {
		return hubtrust.Fingerprint(certs.CA())
	}
	return ""
}

type networkModeOption struct{ Value, Label string }

var networkModeLabels = map[TLSMode]string{
	TLSBuiltin:     "Built-in certificate",
	TLSFiles:       "Certificate files",
	TLSHTTPPrivate: "Plain HTTP on a private network",
	TLSProxy:       "Behind a reverse proxy",
}

var networkEnvNames = []string{"MUXD_HUB_TLS", "MUXD_HUB_PUBLIC_ORIGIN", "MUXD_HUB_LISTEN", "MUXD_HUB_ADDRESSES", "MUXD_HUB_TLS_CERT", "MUXD_HUB_TLS_KEY", "MUXD_HUB_PORT"}

// networkView describes how the Hub is reached now. Form fields start from
// the settings file, which may already hold changes waiting for a restart.
func (h *Hub) networkView() *networkView {
	if h.accounts == nil {
		return nil
	}
	cfg := h.network.Config
	mode := h.networkMode()
	view := &networkView{
		Mode: string(mode), ModeLabel: networkModeLabels[mode], PublicOrigin: h.accounts.origin, Listen: cfg.Listen,
		ConfigPath: h.network.ConfigPath, LocalWorker: "Off", LocalWorkspace: cfg.LocalWorkerWorkspace,
	}
	if view.Listen == "" {
		view.Listen = h.bindAddr
	}
	form := cfg
	if saved, found, err := LoadNetworkConfig(h.network.ConfigPath); err == nil && found {
		form = saved
	}
	view.Addresses, view.CertFile, view.KeyFile = strings.Join(form.Addresses, ", "), form.CertFile, form.KeyFile
	if form.TLSMode != "" && form.TLSMode != mode {
		view.Warning = "The settings file selects " + networkModeLabels[form.TLSMode] + ", which applies when the Hub restarts."
	}
	if h.network.Certs != nil {
		info := h.network.Certs.Info()
		view.Subject, view.Issuer, view.SANs, view.Fingerprint = info.Subject, info.Issuer, info.SANs, info.CAFingerprint
		view.Expires = info.NotAfter.Local().Format("Jan 2 2006")
		view.CADownload = h.network.Certs.CAPEM() != nil
	}
	if cfg.LocalWorker {
		view.LocalWorker = "Offline"
		h.mu.RLock()
		node := h.nodes[h.localWorkerID]
		online := node != nil && node.Status == StatusOnline
		h.mu.RUnlock()
		if online {
			view.LocalWorker = "Online"
		}
	}
	for _, name := range networkEnvNames {
		if strings.TrimSpace(os.Getenv(name)) != "" {
			view.Overridden = append(view.Overridden, name)
		}
	}
	view.ConnectCommand, view.ConnectCode = h.connectDetails()
	for _, m := range []TLSMode{TLSBuiltin, TLSFiles, TLSHTTPPrivate, TLSProxy} {
		view.Modes = append(view.Modes, networkModeOption{Value: string(m), Label: networkModeLabels[m]})
	}
	return view
}

func (h *Hub) renderSettings(w http.ResponseWriter, r *http.Request, status int, network *networkView) {
	data := &templateData{Network: network}
	masked := h.maskedChannelSettings()
	data.SlackBotToken, data.SlackAppToken = masked.SlackBotToken, masked.SlackAppToken
	if status != http.StatusOK {
		w.WriteHeader(status)
	}
	h.renderPage(w, r, "settings", "Settings", data)
}

// saveNetworkSettings stores a new mode or addresses in the settings file.
// The running Hub keeps its listener and certificate until it restarts.
func (h *Hub) saveNetworkSettings(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid network settings", http.StatusBadRequest)
		return
	}
	view := h.networkView()
	if h.network.ConfigPath == "" {
		view.Failed = "This Hub has no settings file to save to. Run muxd hub setup on its computer."
		h.renderSettings(w, r, http.StatusConflict, view)
		return
	}
	saved, _, err := LoadNetworkConfig(h.network.ConfigPath)
	if err != nil {
		view.Failed = err.Error()
		h.renderSettings(w, r, http.StatusConflict, view)
		return
	}
	next := saved
	field := func(name string) string { return strings.TrimSpace(r.PostForm.Get(name)) }
	next.TLSMode, next.PublicOrigin, next.Listen = TLSMode(field("tls_mode")), field("public_origin"), field("listen")
	next.CertFile, next.KeyFile, next.Addresses = field("cert_file"), field("key_file"), nil
	for _, part := range strings.Split(field("addresses"), ",") {
		if part = strings.TrimSpace(part); part != "" {
			next.Addresses = append(next.Addresses, part)
		}
	}
	resolved, err := ResolveNetwork(next, func(string) string { return "" })
	if err == nil && resolved.TLSMode == TLSFiles {
		_, err = OpenFileCerts(resolved.CertFile, resolved.KeyFile)
	}
	if err != nil {
		view.Failed = err.Error()
		h.renderSettings(w, r, http.StatusBadRequest, view)
		return
	}
	if err := SaveNetworkConfig(h.network.ConfigPath, resolved); err != nil {
		view.Failed = "Could not save the network settings: " + err.Error()
		h.renderSettings(w, r, http.StatusInternalServerError, view)
		return
	}
	h.logf("network settings saved via web UI: mode %s, address %s", resolved.TLSMode, resolved.PublicOrigin)
	view = h.networkView()
	view.Notice = "Saved. The new settings apply when the Hub restarts; until then it keeps serving as shown."
	if warning := reconfirmWarning(h.network.Config, h.networkMode(), resolved); warning != "" {
		view.Warning = warning
	}
	h.renderSettings(w, r, http.StatusOK, view)
}

// reconfirmWarning explains when a change will make devices confirm the
// Hub again: a new address (pins are kept per address) or a different
// certificate source. New names on the built-in certificate keep its CA,
// so devices are not asked again.
func reconfirmWarning(current NetworkConfig, mode TLSMode, next NetworkConfig) string {
	switch {
	case next.PublicOrigin != current.PublicOrigin && current.PublicOrigin != "":
		return "The Hub's address changes to " + next.PublicOrigin + ". After the restart, every device must run muxd setup " +
			next.PublicOrigin + " and confirm the certificate fingerprint again."
	case next.TLSMode != mode && (mode.ServesTLS() || next.TLSMode.ServesTLS()):
		return "The certificate changes with the TLS mode. After the restart, devices that confirmed the current fingerprint " +
			"must confirm the new one: muxd setup " + next.PublicOrigin + " --repin."
	case next.TLSMode == TLSFiles && (next.CertFile != current.CertFile || next.KeyFile != current.KeyFile):
		return "The certificate files change. Devices that trusted the old certificate by fingerprint must confirm the new one after the restart."
	}
	return ""
}

// renewNetworkCertificate issues (built-in) or reloads (files) the Hub's
// certificate now. A built-in renewal keeps the CA, so devices are not
// asked to confirm anything.
func (h *Hub) renewNetworkCertificate(w http.ResponseWriter, r *http.Request) {
	if h.network.Certs == nil {
		view := h.networkView()
		view.Failed = "This Hub does not serve its own certificate."
		h.renderSettings(w, r, http.StatusConflict, view)
		return
	}
	err := h.network.Certs.Renew()
	view := h.networkView()
	if err != nil {
		view.Failed = "Could not renew the certificate: " + err.Error()
		h.renderSettings(w, r, http.StatusInternalServerError, view)
		return
	}
	h.logf("Hub certificate renewed via web UI")
	view.Notice = "Certificate renewed. Devices keep working: the fingerprint they confirmed has not changed."
	if h.networkMode() == TLSFiles {
		view.Notice = "Certificate files reloaded."
	}
	h.renderSettings(w, r, http.StatusOK, view)
}

// serveHubCA offers the Hub's CA certificate (never its key) for devices
// that want to install it. It is public: the certificate is not a secret,
// and a device checks its fingerprint before trusting it.
func (h *Hub) serveHubCA(w http.ResponseWriter, r *http.Request) {
	if !h.accounts.validRequest(r) || h.network.Certs == nil {
		http.NotFound(w, r)
		return
	}
	ca := h.network.Certs.CAPEM()
	if ca == nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/x-pem-file")
	w.Header().Set("Content-Disposition", `attachment; filename="muxd-hub-ca.pem"`)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(ca)
}
