// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package roles

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"

	"github.com/batalabs/muxd/internal/cliui"
	"github.com/batalabs/muxd/internal/config"
	"github.com/batalabs/muxd/internal/hubtrust"
)

// terminalSetup chooses the terminal's Hub: from an argument (muxd setup
// <address-or-code>), from a prompt, or, on a terminal with no Hub yet,
// from the first-run wizard.
type terminalSetup struct {
	in          *bufio.Reader // nil: no prompts
	out, stderr io.Writer
	openURL     func(string) error // opens the browser for sign-in; nil prints the link only
	// configureModels sets up this computer's model when the wizard picks
	// the built-in Hub and none is configured yet.
	configureModels func() error
	needsModel      func() bool
}

// SetupTerminalHub selects a local or remote Hub and signs in when needed.
// args may hold a Hub address or a connect code from the Hub, plus
// --fingerprint and --repin.
func SetupTerminalHub(args []string, in io.Reader, out, stderr io.Writer) (string, error) {
	s := terminalSetup{out: out, stderr: stderr, openURL: openBrowser, configureModels: ConfigureWorkerModels,
		needsModel: func() bool { return config.LoadPreferences().Model == "" }}
	if in != nil {
		// One reader for every prompt, so a piped answer is not lost to buffering.
		s.in = bufio.NewReader(in)
	}
	return s.run(args)
}

func (s terminalSetup) run(args []string) (string, error) {
	args, trust, err := parseTrustFlags(args)
	if err != nil {
		return "", err
	}
	if len(args) > 1 || (len(args) == 1 && strings.HasPrefix(args[0], "-")) {
		return "", errors.New("usage: muxd setup [<hub-address> | <connect-code>] [--fingerprint <sha256>] [--repin]")
	}
	if s.in != nil {
		trust.in = s.in
	}
	firstRunLocal := false
	address := ""
	if len(args) == 1 {
		address = args[0]
	} else {
		current, _ := TerminalHub()
		if current == "" {
			current, _ = SavedAccountRemote("")
		}
		if current == "" {
			address, firstRunLocal, err = s.wizard()
		} else {
			address, err = s.promptAddress(current)
		}
		if err != nil {
			return "", err
		}
	}
	if hubtrust.IsConnectCode(address) {
		origin, fingerprint, err := hubtrust.DecodeConnectCode(address)
		if err != nil {
			return "", err
		}
		if fingerprint != "" {
			if trust.fingerprint != "" {
				if given, _ := hubtrust.NormalizeFingerprint(trust.fingerprint); given != fingerprint {
					return "", errors.New("--fingerprint does not match the fingerprint in the connect code")
				}
			}
			// The code carries the fingerprint, so the certificate is
			// checked against it without asking.
			trust.fingerprint = fingerprint
		}
		fmt.Fprintln(s.out, "Connect code for", origin)
		address = origin
	}
	target, err := normalizeTerminalHub(address)
	if err != nil {
		return "", err
	}
	if !LocalTerminalHub(target) {
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
		defer cancel()
		if err := loginHub(ctx, target, trust, s.out, s.stderr, s.openURL); err != nil {
			return "", err
		}
	}
	if err := saveTerminalHub(target); err != nil {
		return "", fmt.Errorf("save terminal Hub: %w", err)
	}
	fmt.Fprintln(s.out, "Selected Hub:", target)
	if firstRunLocal && s.needsModel != nil && s.needsModel() && s.configureModels != nil {
		fmt.Fprintln(s.out, "\nSet up the model this computer's worker uses.")
		if err := s.configureModels(); err != nil {
			return "", err
		}
	}
	return target, nil
}

// wizard is the first-run choice: this computer only, or a shared Hub. It
// reports whether the built-in Hub was chosen.
func (s terminalSetup) wizard() (string, bool, error) {
	theme := cliui.New(s.out)
	fmt.Fprintln(s.out, theme.Title.Render("muxd  /  Get started"))
	fmt.Fprintln(s.out, "  1. On this computer only: the built-in Hub, with a model you set up now")
	fmt.Fprintln(s.out, "  2. Connect to a Hub: enter its address or the connect code it shows")
	choice, err := s.ask("Choose 1 or 2 [1]: ")
	if err != nil {
		return "", false, err
	}
	switch strings.TrimSpace(choice) {
	case "", "1":
		return localhostHub, true, nil
	case "2":
	default:
		if hubtrust.IsConnectCode(choice) || strings.Contains(choice, ".") || strings.Contains(choice, ":") {
			return strings.TrimSpace(choice), false, nil
		}
		return "", false, fmt.Errorf("choose 1 or 2, got %q", strings.TrimSpace(choice))
	}
	fmt.Fprintln(s.out, "Ask the Hub owner for the connect code (on the Hub's Settings page, or the page your invite opened).")
	answer, err := s.ask("Hub address or connect code: ")
	if err != nil {
		return "", false, err
	}
	if answer = strings.TrimSpace(answer); answer == "" {
		return "", false, errors.New("no Hub selected")
	}
	return answer, false, nil
}

func (s terminalSetup) promptAddress(current string) (string, error) {
	theme := cliui.New(s.out)
	fmt.Fprintln(s.out, theme.Title.Render("muxd  /  Connect to a Hub"))
	fmt.Fprintln(s.out, "Enter a Hub URL, IP address or connect code. Use localhost for this computer.")
	answer, err := s.ask(fmt.Sprintf("Hub address [%s]: ", current))
	if err != nil {
		return "", err
	}
	if answer = strings.TrimSpace(answer); answer == "" {
		return current, nil
	}
	return answer, nil
}

func (s terminalSetup) ask(prompt string) (string, error) {
	fmt.Fprint(s.out, prompt)
	if s.in == nil {
		return "", errors.New("no Hub selected")
	}
	raw, err := s.in.ReadString('\n')
	if err != nil && raw == "" {
		return "", errors.New("no Hub selected")
	}
	return raw, nil
}
