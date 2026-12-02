// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package roles

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/batalabs/muxd/internal/cliui"
	"github.com/batalabs/muxd/internal/hub"
)

// HubSetupHelp is the help text for muxd hub setup.
const HubSetupHelp = `Usage: muxd hub setup [flags]
Choose how people reach this shared Hub and save it in
~/.config/muxd/hub-network.json. Run it again to change the answers.

Without flags it asks each question. With --non-interactive it uses the
flags and the defaults, for scripts:
  --address <url|host[:port]>   Address people use (IP, name or URL)
  --tls <mode>                  builtin (default), files, http-private or proxy
  --listen <host:port>          Address to listen on
  --extra-addresses <a,b>       More names or IPs for the built-in certificate
  --cert <file> --key <file>    Certificate and key (files mode)
  --worker[=false]              Run a worker on this machine too (default true)
  --workspace <dir>             That worker's project directory
  --service                     Run the Hub as a systemd service (Linux)
  --config <file>               Settings file to write

On Linux with systemd it also offers to run the Hub in the background, so it
starts at boot (see muxd hub service --help). If that service is already
installed, it is restarted to apply the new settings.`

var tlsModeChoices = []struct {
	mode  hub.TLSMode
	label string
}{
	{hub.TLSBuiltin, "Built-in certificate: HTTPS with this Hub's own authority (recommended)"},
	{hub.TLSFiles, "My certificate files: from tailscale cert, Let's Encrypt or similar"},
	{hub.TLSHTTPPrivate, "Plain HTTP on a private network or VPN: no encryption of its own"},
	{hub.TLSProxy, "Behind my own HTTPS reverse proxy"},
}

// RunHubSetup runs the muxd hub setup wizard.
func RunHubSetup(args []string, in io.Reader, out io.Writer) error {
	return runHubSetup(args, in, out, newHubService)
}

type hubSetupAnswers struct {
	address, mode, listen, extra, cert, key, workspace, config string
	worker, nonInteractive, service                            bool
	set                                                        map[string]bool
}

func parseHubSetupFlags(args []string) (hubSetupAnswers, error) {
	var a hubSetupAnswers
	flags := flag.NewFlagSet("muxd hub setup", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&a.address, "address", "", "")
	flags.StringVar(&a.mode, "tls", "", "")
	flags.StringVar(&a.listen, "listen", "", "")
	flags.StringVar(&a.extra, "extra-addresses", "", "")
	flags.StringVar(&a.cert, "cert", "", "")
	flags.StringVar(&a.key, "key", "", "")
	flags.StringVar(&a.workspace, "workspace", "", "")
	flags.StringVar(&a.config, "config", "", "")
	flags.BoolVar(&a.worker, "worker", true, "")
	flags.BoolVar(&a.nonInteractive, "non-interactive", false, "")
	flags.BoolVar(&a.service, "service", false, "")
	if err := flags.Parse(args); err != nil {
		return a, fmt.Errorf("%w\n%s", err, HubSetupHelp)
	}
	if flags.NArg() != 0 {
		return a, fmt.Errorf("unexpected argument %q\n%s", flags.Arg(0), HubSetupHelp)
	}
	a.set = map[string]bool{}
	flags.Visit(func(f *flag.Flag) { a.set[f.Name] = true })
	return a, nil
}

// service builds the background-service manager for the chosen workspace;
// tests pass one that never touches systemd.
func runHubSetup(args []string, in io.Reader, out io.Writer, service func(workDir string) hubService) error {
	a, err := parseHubSetupFlags(args)
	if err != nil {
		return err
	}
	path := a.config
	if path == "" {
		path = hub.NetworkConfigPath()
	}
	saved, _, err := hub.LoadNetworkConfig(path)
	if err != nil {
		return fmt.Errorf("%w; fix or remove the file and run muxd hub setup again", err)
	}
	ask := newSetupPrompter(in, out, a.nonInteractive)
	if !a.nonInteractive {
		fmt.Fprintln(out, cliui.New(out).Title.Render("muxd  /  Hub network setup"))
	}
	cfg, err := hubSetupQuestions(ask, a, saved)
	if err != nil {
		return err
	}
	resolved, err := hub.ResolveNetwork(cfg, func(string) string { return "" })
	if err != nil {
		return err
	}
	if resolved.TLSMode == hub.TLSFiles {
		if _, err := hub.OpenFileCerts(resolved.CertFile, resolved.KeyFile); err != nil {
			return err
		}
	}
	if err := hub.SaveNetworkConfig(path, resolved); err != nil {
		return err
	}
	fmt.Fprintf(out, "\nSaved %s\n", path)
	return finishHubSetup(ask, a, out, resolved, service(resolved.LocalWorkerWorkspace))
}

// finishHubSetup starts or restarts the background service when there is
// one or the owner asks for it, and otherwise explains how to start the Hub.
func finishHubSetup(ask setupPrompter, a hubSetupAnswers, out io.Writer, cfg hub.NetworkConfig, svc hubService) error {
	if svc.goos == "linux" && svc.installed() {
		// Rewrite the unit too: the project directory or the muxd path may
		// have changed, and an older unit may be broken.
		fmt.Fprintf(out, "Updating the %s service to apply these settings...\n", hubServiceName)
		if err := svc.install(out); err != nil {
			return err
		}
		printServiceCommands(out)
		return nil
	}
	if svc.available() {
		want := a.service
		if !a.set["service"] && !ask.fixed {
			fmt.Fprintln(out)
			want = ask.yesNo("Run the Hub in the background, so it starts with this computer (systemd service)?", true)
		}
		if want {
			if err := svc.install(out); err != nil {
				return err
			}
			printServiceCommands(out)
			return nil
		}
	} else if a.service {
		return errNoSystemd
	}
	return printHubNextSteps(out, cfg)
}

func printServiceCommands(out io.Writer) {
	t := cliui.New(out)
	fmt.Fprintf(out, "  %s %s\n\n", t.Muted.Render("Manage it with:"), "muxd hub service status | logs | restart | uninstall")
}

func hubSetupQuestions(ask setupPrompter, a hubSetupAnswers, saved hub.NetworkConfig) (hub.NetworkConfig, error) {
	cfg := hub.NetworkConfig{}
	address := pick(a.set["address"], a.address, saved.PublicOrigin, defaultHubAddress())
	address = ask.line("Address people will use to reach this Hub (IP address, name or URL)", address, a.set["address"])
	if address == "" {
		return cfg, errors.New("enter the address people will use to reach this Hub")
	}

	mode := pick(a.set["tls"], a.mode, string(saved.TLSMode), string(hub.TLSBuiltin))
	if !a.set["tls"] && !ask.fixed {
		fmt.Fprintln(ask.out, "\nHow should this Hub encrypt its traffic?")
		current := 1
		for i, choice := range tlsModeChoices {
			if string(choice.mode) == mode {
				current = i + 1
			}
			fmt.Fprintf(ask.out, "  %d. %s\n", i+1, choice.label)
		}
		answer := ask.line("Choose 1-4", strconv.Itoa(current), false)
		mode = answer
		if n, err := strconv.Atoi(answer); err == nil && n >= 1 && n <= len(tlsModeChoices) {
			mode = string(tlsModeChoices[n-1].mode)
		}
	}
	cfg.TLSMode = hub.TLSMode(strings.ToLower(strings.TrimSpace(mode)))
	switch cfg.TLSMode {
	case hub.TLSBuiltin, hub.TLSFiles, hub.TLSHTTPPrivate, hub.TLSProxy:
	default:
		return cfg, fmt.Errorf("the TLS mode must be builtin, files, proxy or http-private, got %q", mode)
	}
	cfg.PublicOrigin = hubOriginFor(address, cfg.TLSMode)
	if cfg.TLSMode == hub.TLSHTTPPrivate && !ask.fixed {
		fmt.Fprintln(ask.out, "\nPlain HTTP sends passwords and sessions unencrypted. Only the VPN or LAN protects them.")
	}

	if cfg.TLSMode == hub.TLSFiles {
		cfg.CertFile = ask.line("Certificate file (for example from tailscale cert)", pick(a.set["cert"], a.cert, saved.CertFile, ""), a.set["cert"])
		cfg.KeyFile = ask.line("Private key file", pick(a.set["key"], a.key, saved.KeyFile, ""), a.set["key"])
	}

	listen := a.listen
	if !a.set["listen"] {
		listen = ""
		if saved.TLSMode == cfg.TLSMode && saved.PublicOrigin == cfg.PublicOrigin {
			listen = saved.Listen
		}
		if listen == "" {
			if probe, err := hub.ResolveNetwork(hub.NetworkConfig{TLSMode: cfg.TLSMode, PublicOrigin: cfg.PublicOrigin}, func(string) string { return "" }); err == nil {
				listen = probe.Listen
			}
		}
	}
	cfg.Listen = ask.line("Address to listen on (host:port)", listen, a.set["listen"])

	if cfg.TLSMode == hub.TLSBuiltin {
		extra := pick(a.set["extra-addresses"], a.extra, strings.Join(saved.Addresses, ", "), "")
		extra = ask.line("Other names or IPs devices may use, comma separated (none)", extra, a.set["extra-addresses"])
		for _, part := range strings.Split(extra, ",") {
			if part = strings.TrimSpace(part); part != "" && !strings.EqualFold(part, "none") {
				cfg.Addresses = append(cfg.Addresses, part)
			}
		}
	}

	worker := a.worker
	if !a.set["worker"] {
		worker = saved.LocalWorker || saved.PublicOrigin == ""
		worker = ask.yesNo("Run a worker on this machine too?", worker)
	}
	cfg.LocalWorker = worker
	if worker {
		cwd, _ := os.Getwd()
		workspace := pick(a.set["workspace"], a.workspace, saved.LocalWorkerWorkspace, cwd)
		workspace = ask.line("Project directory for that worker", workspace, a.set["workspace"])
		abs, err := filepath.Abs(workspace)
		if info, statErr := os.Stat(abs); err != nil || statErr != nil || !info.IsDir() {
			return cfg, fmt.Errorf("the worker's project directory %q must be an existing directory", workspace)
		}
		cfg.LocalWorkerWorkspace = abs
	}
	return cfg, nil
}

// hubOriginFor turns what the owner typed into an origin for the mode:
// https:// (or http:// in plain-HTTP mode), with port 4097 unless they gave
// one. Behind a proxy the port is the proxy's, so none is added.
func hubOriginFor(address string, mode hub.TLSMode) string {
	address = strings.TrimRight(strings.TrimSpace(address), "/")
	if strings.Contains(address, "://") {
		return address
	}
	scheme := "https"
	if mode == hub.TLSHTTPPrivate {
		scheme = "http"
	}
	if ip := net.ParseIP(address); ip != nil && strings.Contains(address, ":") {
		address = "[" + address + "]"
	}
	if _, _, err := net.SplitHostPort(address); err != nil && mode != hub.TLSProxy {
		address = net.JoinHostPort(strings.Trim(address, "[]"), strconv.Itoa(defaultHubPort))
	}
	return scheme + "://" + address
}

// defaultHubAddress suggests this computer's first private IPv4 address.
func defaultHubAddress() string {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return ""
	}
	for _, addr := range addrs {
		ipNet, ok := addr.(*net.IPNet)
		if ok && ipNet.IP.To4() != nil && !ipNet.IP.IsLoopback() && hub.PrivateAddress(ipNet.IP.String()) && !ipNet.IP.IsLinkLocalUnicast() {
			return ipNet.IP.String()
		}
	}
	return ""
}

func pick(set bool, flagValue, saved, fallback string) string {
	if set {
		return flagValue
	}
	if saved != "" {
		return saved
	}
	return fallback
}

// setupPrompter asks one question per line, offering a default. With fixed
// set (non-interactive) it never reads and answers every question with the
// default.
type setupPrompter struct {
	in    *bufio.Reader
	out   io.Writer
	fixed bool
}

func newSetupPrompter(in io.Reader, out io.Writer, fixed bool) setupPrompter {
	p := setupPrompter{out: out, fixed: fixed || in == nil}
	if in != nil {
		p.in = bufio.NewReader(in)
	}
	return p
}

func (p setupPrompter) line(question, def string, given bool) string {
	if p.fixed || given {
		return def
	}
	if def != "" {
		fmt.Fprintf(p.out, "%s [%s]: ", question, def)
	} else {
		fmt.Fprintf(p.out, "%s: ", question)
	}
	answer, _ := p.in.ReadString('\n')
	if answer = strings.TrimSpace(answer); answer != "" {
		return answer
	}
	return def
}

func (p setupPrompter) yesNo(question string, def bool) bool {
	hint := "Y/n"
	if !def {
		hint = "y/N"
	}
	if p.fixed {
		return def
	}
	fmt.Fprintf(p.out, "%s [%s]: ", question, hint)
	answer, _ := p.in.ReadString('\n')
	switch strings.ToLower(strings.TrimSpace(answer)) {
	case "y", "yes":
		return true
	case "n", "no":
		return false
	}
	return def
}

func printHubNextSteps(out io.Writer, cfg hub.NetworkConfig) error {
	fingerprint := ""
	switch cfg.TLSMode {
	case hub.TLSBuiltin:
		dir, err := hubTLSDir()
		if err != nil {
			return err
		}
		certs, err := hub.OpenBuiltinCerts(dir, cfg.SANs())
		if err != nil {
			return err
		}
		fingerprint = certs.Info().CAFingerprint
	case hub.TLSFiles:
		certs, err := hub.OpenFileCerts(cfg.CertFile, cfg.KeyFile)
		if err != nil {
			return err
		}
		fingerprint = certs.Info().CAFingerprint
	}
	fmt.Fprintf(out, "\nHub address: %s (TLS mode %s, listening on %s)\n", cfg.PublicOrigin, cfg.TLSMode, cfg.Listen)
	switch cfg.TLSMode {
	case hub.TLSBuiltin:
		fmt.Fprintf(out, "Certificate fingerprint (SHA-256), to share with your devices:\n  %s\n", fingerprint)
	case hub.TLSFiles:
		fmt.Fprintf(out, "Certificate fingerprint (SHA-256): %s\n", fingerprint)
		fmt.Fprintln(out, "Renewed files (tailscale cert, certbot) are picked up without restarting the Hub.")
	case hub.TLSHTTPPrivate:
		fmt.Fprintln(out, plainHTTPWarning(cfg))
	case hub.TLSProxy:
		fmt.Fprintf(out, "Point your HTTPS reverse proxy at http://%s and keep the Host header.\n", cfg.Listen)
	}
	fmt.Fprintln(out, "\nNext steps:")
	fmt.Fprintln(out, "  1. Start the Hub on this computer:  muxd hub")
	fmt.Fprintf(out, "  2. Open %s/setup and enter the setup code it prints, to create the owner.\n", cfg.PublicOrigin)
	if cfg.TLSMode == hub.TLSBuiltin {
		fmt.Fprintf(out, "  3. On each device:  muxd setup %s --fingerprint %s\n", cfg.PublicOrigin, fingerprint)
		fmt.Fprintln(out, "     (or run muxd setup with the address and compare the fingerprint it shows)")
	} else {
		fmt.Fprintf(out, "  3. On each device:  muxd setup %s\n", cfg.PublicOrigin)
	}
	if cfg.LocalWorker {
		fmt.Fprintf(out, "  4. The worker on this machine (project %s) appears in Worker access. Grant it to members there.\n", cfg.LocalWorkerWorkspace)
	}
	return nil
}
