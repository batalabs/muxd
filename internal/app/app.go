// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

// Package app runs the muxd terminal and its commands.
package app

import (
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/batalabs/muxd/internal/config"
	"github.com/batalabs/muxd/internal/daemon"
	"github.com/batalabs/muxd/internal/provider"
	"github.com/batalabs/muxd/internal/roles"
	"github.com/batalabs/muxd/internal/tools"
	"github.com/batalabs/muxd/internal/tui"
)

// CLIConfig holds parsed CLI flags. Credential is the saved account sign-in
// for Remote, which must be a shared Hub's HTTPS origin.
type CLIConfig struct {
	Version    bool
	Remote     string
	Credential string
}

// Run is the main orchestrator. It returns an error for main() to handle.
func Run(version string, cfg CLIConfig) error {
	if cfg.Version {
		fmt.Printf("muxd %s\n", version)
		return nil
	}

	prefs := config.LoadPreferences()

	// Remote mode: a shared Hub chosen with --remote or muxd setup
	if cfg.Remote != "" {
		return runRemote(version, prefs, cfg.Remote, cfg.Credential)
	}

	// Default: discover local daemon or prompt to connect
	return runLocal(version, prefs)
}

// runLocal discovers a running daemon and connects to it.
// If no daemon is found, it prints a helpful message and exits.
func runLocal(version string, prefs config.Preferences) error {
	lf, lfErr := daemon.ReadLockfile()
	if lfErr != nil || daemon.IsLockfileStale(lf) {
		return fmt.Errorf("no local worker is ready; run muxd start or choose a Hub with muxd setup")
	}

	dc := daemon.NewDaemonClient(lf.Port)
	dc.SetAuthToken(lf.Token)

	info, err := dc.HealthCheck()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Worker on port %d not responding: %v\n", lf.Port, err)
		fmt.Fprintln(os.Stderr, "Use muxd stop and muxd start to restart the built-in Hub and worker.")
		return fmt.Errorf("worker not responding")
	}

	if info.Provider == "" || info.Model == "" {
		fmt.Fprintf(os.Stderr, "Connected to worker on port %d (pid %d), but no model is configured\n", lf.Port, info.PID)
		fmt.Fprintln(os.Stderr, "Run muxd dashboard and add a model on the Models page.")
		return fmt.Errorf("no model configured")
	}

	fmt.Fprintf(os.Stderr, "Connected to worker on port %d (%s/%s)\n", lf.Port, info.Provider, info.Model)

	modelLabel := prefs.Model
	var modelID string
	if modelLabel != "" {
		_, modelID = provider.ResolveProviderAndModel(modelLabel, prefs.Provider)
	}

	// Create session via daemon client (no local store needed)
	cwd, _ := os.Getwd()
	if cwd == "" {
		cwd = "."
	}
	sessionID, err := dc.CreateSession(cwd, modelID)
	if err != nil {
		return fmt.Errorf("creating session: %w", err)
	}
	session, err := dc.GetSession(sessionID)
	if err != nil {
		return fmt.Errorf("loading session: %w", err)
	}

	fmt.Println()

	m := tui.InitialModel(dc, version, modelLabel, modelID, nil, session, false, nil, prefs, "")
	m.SetDashboardOpener(openDashboard)
	p := tea.NewProgram(m, tea.WithAltScreen(), tea.WithMouseCellMotion())
	tui.SetProgram(p)
	setupTUICallbacks()
	if _, err := p.Run(); err != nil {
		return fmt.Errorf("muxd failed: %w", err)
	}
	return nil
}

// runRemote connects to a shared Hub with the terminal's saved account
// sign-in and starts the TUI.
func runRemote(version string, prefs config.Preferences, remoteAddr, credential string) error {
	baseURL, err := remoteURL(remoteAddr)
	if err != nil {
		return err
	}
	if credential == "" {
		return fmt.Errorf("this terminal is not signed in to %s; run muxd login %s", baseURL, baseURL)
	}
	// Sign-in accepted plain HTTP only for a Hub on a private address.
	if !strings.HasPrefix(baseURL, "https://") && !strings.HasPrefix(baseURL, "http://") {
		return fmt.Errorf("saved Hub sign-in requires an HTTPS Hub")
	}
	dc := daemon.NewDaemonClient(0)
	dc.SetBaseURL(baseURL)
	dc.RestrictRedirects()

	info, err := dc.HealthCheck()
	if err != nil {
		return fmt.Errorf("cannot reach %s: %w", remoteAddr, err)
	}
	if info.Mode != "hub" {
		return fmt.Errorf("saved account destination is not a Hub")
	}
	dc.SetAuthToken(credential)

	modelLabel := prefs.Model
	var modelID string
	if modelLabel != "" {
		_, modelID = provider.ResolveProviderAndModel(modelLabel, prefs.Provider)
	}

	fmt.Println()
	fmt.Fprintf(os.Stderr, "Connected to hub on %s\n", remoteAddr)
	m := tui.InitialModel(dc, version, modelLabel, modelID, nil, nil, false, nil, prefs, "")
	m.SetAccountHubConnection(baseURL, credential)
	m.SetDashboardOpener(openDashboard)
	p := tea.NewProgram(m, tea.WithAltScreen(), tea.WithMouseCellMotion())
	tui.SetProgram(p)
	setupTUICallbacks()
	if _, err := p.Run(); err != nil {
		return fmt.Errorf("muxd failed: %w", err)
	}
	return nil
}

func remoteURL(address string) (string, error) {
	address = strings.TrimSpace(address)
	if !strings.Contains(address, "://") {
		address = "http://" + address
	}
	u, err := url.Parse(address)
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") ||
		u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return "", fmt.Errorf("--remote expects a host:port or an HTTP(S) origin")
	}
	return strings.TrimSuffix(u.String(), "/"), nil
}

// setupTUICallbacks wires up the consult response channel.
func setupTUICallbacks() {
	tools.SendConsultResponse = func(model, response string) {
		if tui.Prog != nil {
			tui.Prog.Send(tui.ConsultResponseMsg{Model: model, Text: response})
		}
	}
}

// openDashboard opens the Hub dashboard for the terminal's F4 and
// /dashboard: the shared Hub's address, or the built-in Hub's dashboard
// signed in (starting that Hub quietly if needed).
func openDashboard(sharedHubURL string) error {
	if sharedHubURL != "" {
		return roles.OpenURL(sharedHubURL)
	}
	return roles.OpenLocalDashboardTo(io.Discard)
}
