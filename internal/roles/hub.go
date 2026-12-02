// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package roles

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/batalabs/muxd/internal/config"
	"github.com/batalabs/muxd/internal/hub"
	"github.com/batalabs/muxd/internal/store"
)

// SharedHubHelp is the help text for muxd hub.
const SharedHubHelp = `Start the shared Hub in the foreground.

Run muxd hub setup first to choose the Hub's address and TLS mode; it saves
them in ~/.config/muxd/hub-network.json. Each setting can also be set, or
overridden, with an environment variable in this terminal:
  MUXD_HUB_PUBLIC_ORIGIN   Address people use, such as https://192.168.1.10:4097
  MUXD_HUB_TLS             builtin, files, proxy or http-private (see below)
  MUXD_HUB_LISTEN          Address to listen on, such as 0.0.0.0:4097 or a VPN IP
  MUXD_HUB_ADDRESSES       Extra names or IPs for the certificate, comma separated
  MUXD_HUB_TLS_CERT        Certificate file (files mode)
  MUXD_HUB_TLS_KEY         Private key file (files mode)
  MUXD_HUB_PORT            Loopback port behind a reverse proxy (default 4097)

TLS modes:
  builtin       HTTPS with the Hub's own certificate authority. Devices confirm
                its fingerprint once, which the Hub prints at start.
  files         HTTPS with a certificate you supply, such as from tailscale cert
                or Let's Encrypt. Renewed files are picked up without a restart.
  proxy         Plain HTTP on 127.0.0.1 behind your own HTTPS reverse proxy.
                This is the default when only MUXD_HUB_PUBLIC_ORIGIN is set.
  http-private  Plain HTTP on a private or VPN address only. The network is
                the only protection; use it only on a VPN such as Tailscale.

On first start the Hub prints a one-time setup code. Open
<public-origin>/setup and enter it to create the owner account, then invite
members from the Members page.

To sign in through an OpenID Connect provider instead, also set:
  MUXD_HUB_OIDC_ISSUER           OpenID Connect issuer URL
  MUXD_HUB_OIDC_CLIENT_ID        Identity provider's client ID
  MUXD_HUB_OIDC_OWNER_SUBJECT    Owner's subject (sub) from the identity provider
  MUXD_HUB_OIDC_CLIENT_SECRET    Optional, when the provider requires it
and register <public-origin>/auth/oidc/callback with the identity provider.
A Hub uses passwords or OpenID Connect, never both.

Forgot a password? On the Hub's computer run
  muxd hub reset-password <username>
to print a one-time reset link.
For a Hub and worker on this computer only, use muxd start.`

// RunHub runs the shared Hub in the foreground until interrupted. It needs
// the settings listed in SharedHubHelp.
func RunHub(version string) error {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	return runHub(ctx, version, nil, nil)
}

// runHub runs the shared Hub, or the built-in local Hub when localReady is
// set. The local Hub binds to 127.0.0.1 and authenticates its own worker and
// the CLI with a private random credential that users never see.
func runHub(ctx context.Context, version string, localReady chan<- localHub, stopLocal func()) error {
	var settings sharedHubSettings
	if localReady == nil {
		var err error
		settings, err = sharedHubConfig()
		if err != nil {
			return err
		}
	}
	unlock, err := lockRole("hub")
	if err != nil {
		return err
	}
	defer unlock()
	logger := config.NewLogger()
	defer logger.Close()

	prefs := config.LoadPreferences()

	hubDB, err := hub.OpenHubStore()
	if err != nil {
		return fmt.Errorf("opening hub database: %w", err)
	}
	defer hubDB.Close()

	st, err := store.OpenStore()
	if err != nil {
		return fmt.Errorf("opening store: %w", err)
	}
	defer func() { _ = st.Close() }()

	h := hub.NewHub(hubDB, &prefs, logger, "")
	h.SetVersion(version)
	h.SetStore(st)

	port := defaultHubPort
	var banner hubBanner
	if localReady != nil {
		h.SetLocalMode()
		h.SetLocalStop(stopLocal)
	} else {
		network, err := openHubNetwork(settings, os.Stdout)
		if err != nil {
			return err
		}
		h.SetNetwork(network)
		banner = newHubBanner(version, settings, network)
		// systemd sets INVOCATION_ID for every unit it starts.
		banner.service = os.Getenv("INVOCATION_ID") != ""
		var host string
		host, port, err = splitHubListen(settings.network.Listen)
		if err != nil {
			return err
		}
		h.SetBindAddress(host)
	}
	if localReady == nil && settings.oidc != nil {
		discovery, cancel := context.WithTimeout(ctx, 12*time.Second)
		err := h.EnableAccounts(discovery, *settings.oidc)
		cancel()
		if err != nil {
			return fmt.Errorf("configure Hub accounts: %w", err)
		}
	} else if localReady == nil {
		start, err := h.EnablePasswordAccounts(ctx, settings.origin)
		if err != nil {
			return fmt.Errorf("configure Hub accounts: %w", err)
		}
		banner.setupCode = start.SetupCode
	}

	var stopWorker func() error
	return serveRole(ctx, h.Ready(), func() error { return h.Start(port) }, func(shutdown context.Context) error {
		var workerErr error
		if stopWorker != nil {
			workerErr = stopWorker()
		}
		return errors.Join(h.Shutdown(shutdown), workerErr)
	}, func() {
		if localReady != nil {
			localReady <- localHub{url: fmt.Sprintf("http://127.0.0.1:%d", h.Port()), credential: h.AuthToken(), setModelReloader: h.SetLocalModelReloader}
			return
		}
		if settings.network.LocalWorker {
			stopWorker, banner.worker = startSameMachineWorker(ctx, version, h, settings.network)
			banner.workerOK = stopWorker != nil
		}
		banner.print(os.Stdout)
	})
}

// sharedHubSettings selects the shared Hub's sign-in mode: OpenID Connect
// when oidc is set, built-in password accounts otherwise.
type sharedHubSettings struct {
	origin     string
	oidc       *hub.AccountConfig
	network    hub.NetworkConfig
	configPath string
}

const defaultHubPort = 4097

// RunHubResetPassword prints a one-time password reset link for username. It
// runs on the Hub's computer, which is what makes it safe to offer.
func RunHubResetPassword(args []string, out io.Writer) error {
	if len(args) != 1 || strings.HasPrefix(args[0], "-") {
		return errors.New("usage: muxd hub reset-password <username>")
	}
	origin := strings.TrimSpace(os.Getenv("MUXD_HUB_PUBLIC_ORIGIN"))
	if origin == "" {
		if file, _, err := hub.LoadNetworkConfig(hub.NetworkConfigPath()); err == nil {
			origin = file.PublicOrigin
		}
	}
	if origin == "" {
		return errors.New("set MUXD_HUB_PUBLIC_ORIGIN to the Hub's public address, or run muxd hub setup, so the link points at it")
	}
	db, err := hub.OpenHubStore()
	if err != nil {
		return fmt.Errorf("opening the Hub database: %w", err)
	}
	defer db.Close()
	link, expires, err := hub.IssuePasswordReset(context.Background(), db, origin, args[0], time.Now())
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Reset link for %s (works once, expires %s):\n%s\n", strings.ToLower(args[0]), expires.Local().Format("Jan 2 15:04"), link)
	return nil
}
