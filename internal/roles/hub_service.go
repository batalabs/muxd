// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package roles

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/batalabs/muxd/internal/cliui"
	"github.com/batalabs/muxd/internal/config"
	"github.com/batalabs/muxd/internal/hub"
)

// HubServiceHelp is the help text for muxd hub service.
const HubServiceHelp = `Usage: muxd hub service <install|uninstall|restart|status|logs>
Run the shared Hub in the background with systemd (Linux), so it starts when
this computer starts, restarts if it stops, and keeps running after you log
out. muxd hub setup offers to do this for you.

  install     Install and start the muxd-hub user service
  uninstall   Stop it and remove the service (settings and data are kept)
  restart     Restart it, for example after muxd hub setup or an update
  status      Show whether it runs, and its latest startup summary
  logs        Follow its output (Ctrl+C stops following, not the Hub)

restart, uninstall and install ask first when sessions are working, because
stopping the Hub stops them. Add --yes to go ahead without asking.`

const hubServiceName = "muxd-hub"

// hubService manages the muxd-hub systemd user service. Its fields are
// swapped in tests; newHubService fills them for this computer.
type hubService struct {
	goos     string
	unitDir  string // ~/.config/systemd/user
	exe      string // absolute path of this muxd executable
	workDir  string // directory the Hub starts in
	username string
	run      func(name string, args ...string) (string, error)
	follow   func(name string, args ...string) error // runs attached to this terminal
	wait     time.Duration
	// turns lists the sessions the service process is running a turn in;
	// confirm asks the owner a yes/no question. assumeYes (--yes) skips it.
	turns     func(pid int) ([]string, error)
	confirm   func(question string) bool
	assumeYes bool
}

func newHubService(workDir string) hubService {
	home, _ := os.UserHomeDir()
	exe, err := os.Executable()
	if err == nil {
		if resolved, err := filepath.EvalSymlinks(exe); err == nil {
			exe = resolved
		}
	}
	if workDir == "" {
		workDir = home
	}
	name := os.Getenv("USER")
	if u, err := user.Current(); err == nil && u.Username != "" {
		name = u.Username
	}
	return hubService{
		goos: runtime.GOOS, unitDir: filepath.Join(home, ".config", "systemd", "user"),
		exe: exe, workDir: workDir, username: name, wait: 3 * time.Second,
		turns: runningTurns, confirm: confirmFromStdin(os.Stdout),
		run: func(name string, args ...string) (string, error) {
			out, err := exec.Command(name, args...).CombinedOutput()
			return strings.TrimSpace(string(out)), err
		},
		follow: func(name string, args ...string) error {
			cmd := exec.Command(name, args...)
			cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
			return cmd.Run()
		},
	}
}

var errNoSystemd = errors.New("running the Hub as a service needs Linux with systemd; on this computer keep muxd hub running in a terminal (or tmux)")

// available reports whether this computer has a systemd user manager.
func (s hubService) available() bool {
	if s.goos != "linux" {
		return false
	}
	_, err := s.run("systemctl", "--user", "show-environment")
	return err == nil
}

func (s hubService) unitPath() string { return filepath.Join(s.unitDir, hubServiceName+".service") }

func (s hubService) installed() bool {
	_, err := os.Stat(s.unitPath())
	return err == nil
}

// unit is the systemd unit file. systemd expands % specifiers everywhere, so
// a literal % is written %%. ExecStart splits on spaces, so the executable is
// quoted there; WorkingDirectory takes the rest of the line as the path and
// rejects quotes.
func (s hubService) unit() string {
	escape := strings.NewReplacer("%", "%%").Replace
	quote := func(p string) string {
		return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(escape(p)) + `"`
	}
	return strings.Join([]string{
		"# Written by muxd hub service install. Remove with muxd hub service uninstall.",
		"[Unit]",
		"Description=muxd shared Hub",
		"After=network-online.target",
		"Wants=network-online.target",
		"",
		"[Service]",
		"ExecStart=" + quote(s.exe) + " hub",
		// A service has no logged-in user to unlock a desktop keyring, so
		// it keeps its keys in the private credentials file.
		"Environment=" + config.CredentialStoreEnv + "=file",
		"WorkingDirectory=" + escape(s.workDir),
		"Restart=on-failure",
		"RestartSec=5",
		"",
		"[Install]",
		"WantedBy=default.target",
		"",
	}, "\n")
}

func (s hubService) systemctl(args ...string) error {
	out, err := s.run("systemctl", append([]string{"--user"}, args...)...)
	if err != nil {
		if out != "" {
			return fmt.Errorf("systemctl --user %s: %s", strings.Join(args, " "), out)
		}
		return fmt.Errorf("systemctl --user %s: %w", strings.Join(args, " "), err)
	}
	return nil
}

// install writes the unit, starts the service and keeps it running after
// logout. It prints the Hub's startup summary once the service is up.
func (s hubService) install(out io.Writer) error {
	if !s.available() {
		return errNoSystemd
	}
	if err := s.allowStop(out, "Restarting the Hub", "Restart"); err != nil {
		return err
	}
	if err := os.MkdirAll(s.unitDir, 0o755); err != nil {
		return fmt.Errorf("creating %s: %w", s.unitDir, err)
	}
	if err := os.WriteFile(s.unitPath(), []byte(s.unit()), 0o644); err != nil {
		return fmt.Errorf("writing %s: %w", s.unitPath(), err)
	}
	if err := s.systemctl("daemon-reload"); err != nil {
		return err
	}
	if err := s.systemctl("enable", hubServiceName); err != nil {
		return err
	}
	if err := s.systemctl("restart", hubServiceName); err != nil {
		return err
	}
	t := cliui.New(out)
	fmt.Fprintf(out, "%s Installed and started the %s service (%s)\n", t.Accent.Render("✓"), hubServiceName, s.unitPath())
	s.ensureLinger(out)
	return s.printLatest(out)
}

// ensureLinger lets the service run while nobody is logged in and start at
// boot. Most systems let a user enable it for themselves; otherwise it
// prints the sudo command.
func (s hubService) ensureLinger(out io.Writer) {
	if s.username == "" {
		return
	}
	if state, err := s.run("loginctl", "show-user", s.username, "--property=Linger", "--value"); err == nil && state == "yes" {
		return
	}
	if _, err := s.run("loginctl", "enable-linger", s.username); err == nil {
		return
	}
	t := cliui.New(out)
	fmt.Fprintf(out, "%s To keep the Hub running after you log out and start it at boot, run once:\n  %s\n",
		t.Warn.Render("!"), t.Strong.Render("sudo loginctl enable-linger "+s.username))
}

// printLatest waits for the service to start and prints its latest startup
// summary from the journal, which includes the setup code on first start.
func (s hubService) printLatest(out io.Writer) error {
	time.Sleep(s.wait)
	if state, _ := s.run("systemctl", "--user", "is-active", hubServiceName); state != "active" {
		logs, _ := s.run("journalctl", "--user", "-u", hubServiceName, "-n", "20", "--no-pager", "-o", "cat")
		return fmt.Errorf("the %s service is %s:\n%s", hubServiceName, state, logs)
	}
	logs, err := s.run("journalctl", "--user", "-u", hubServiceName, "-n", "60", "--no-pager", "-o", "cat")
	if err != nil {
		fmt.Fprintf(out, "The Hub is running. See its output with: muxd hub service logs\n")
		return nil
	}
	fmt.Fprintln(out, latestBanner(logs))
	return nil
}

// latestBanner keeps the journal lines from the last startup summary on.
// The journal drops empty lines, so the gaps between sections come back.
func latestBanner(logs string) string {
	lines := strings.Split(logs, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if strings.Contains(lines[i], "muxd hub") && strings.Contains(lines[i], "✻") {
			return spaceBannerSections(lines[i:])
		}
	}
	return logs
}

// bannerSections are the lines that start a section of the Hub banner.
var bannerSections = []string{"Address ", "Connect a device", "First start", "Running ", "✓ Worker"}

func spaceBannerSections(lines []string) string {
	var b strings.Builder
	b.WriteString("\n")
	for i, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		plain := strings.TrimSpace(stripANSI(line))
		for _, start := range bannerSections {
			if i > 0 && strings.HasPrefix(plain, start) {
				b.WriteString("\n")
				break
			}
		}
		b.WriteString(line + "\n")
	}
	return b.String()
}

// stripANSI removes color codes, so section starts match with or without them.
func stripANSI(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '[' {
			j := i + 2
			for j < len(s) && (s[j] < '@' || s[j] > '~') {
				j++
			}
			i = j
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func (s hubService) uninstall(out io.Writer) error {
	if !s.installed() {
		fmt.Fprintf(out, "The %s service is not installed.\n", hubServiceName)
		return nil
	}
	if err := s.allowStop(out, "Removing the service", "Remove it"); err != nil {
		return err
	}
	if err := s.systemctl("disable", "--now", hubServiceName); err != nil {
		return err
	}
	if err := os.Remove(s.unitPath()); err != nil {
		return fmt.Errorf("removing %s: %w", s.unitPath(), err)
	}
	if err := s.systemctl("daemon-reload"); err != nil {
		return err
	}
	fmt.Fprintf(out, "Stopped and removed the %s service. Settings and data are kept; start the Hub with muxd hub.\n", hubServiceName)
	return nil
}

func (s hubService) restart(out io.Writer) error {
	if !s.installed() {
		return fmt.Errorf("the %s service is not installed; run muxd hub service install", hubServiceName)
	}
	if err := s.allowStop(out, "Restarting the Hub", "Restart"); err != nil {
		return err
	}
	if err := s.systemctl("restart", hubServiceName); err != nil {
		return err
	}
	return s.printLatest(out)
}

func (s hubService) status(out io.Writer) error {
	if !s.installed() {
		fmt.Fprintf(out, "The %s service is not installed. Install it with: muxd hub service install\n", hubServiceName)
		return nil
	}
	active, _ := s.run("systemctl", "--user", "is-active", hubServiceName)
	enabled, _ := s.run("systemctl", "--user", "is-enabled", hubServiceName)
	t := cliui.New(out)
	state := t.Warn.Render(active)
	if active == "active" {
		state = t.Accent.Render("running")
	}
	fmt.Fprintf(out, "%s service: %s, starts at boot: %s\n", hubServiceName, state, enabled)
	if logs, err := s.run("journalctl", "--user", "-u", hubServiceName, "-n", "60", "--no-pager", "-o", "cat"); err == nil && logs != "" {
		fmt.Fprintln(out, latestBanner(logs))
	}
	return nil
}

// RunHubService runs muxd hub service <command>.
func RunHubService(args []string, out io.Writer) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprintln(out, HubServiceHelp)
		return nil
	}
	yes := false
	var rest []string
	for _, arg := range args {
		if arg == "--yes" || arg == "-y" {
			yes = true
			continue
		}
		rest = append(rest, arg)
	}
	args = rest
	if len(args) != 1 {
		return fmt.Errorf("expected one command, got %q\n%s", strings.Join(args, " "), HubServiceHelp)
	}
	cfg, _, _ := hub.LoadNetworkConfig(hub.NetworkConfigPath())
	s := newHubService(cfg.LocalWorkerWorkspace)
	s.assumeYes = yes
	if s.goos != "linux" {
		return errNoSystemd
	}
	switch args[0] {
	case "install":
		return s.install(out)
	case "uninstall":
		return s.uninstall(out)
	case "restart":
		return s.restart(out)
	case "status":
		return s.status(out)
	case "logs":
		return s.follow("journalctl", "--user", "-u", hubServiceName, "-f", "-o", "cat", "-n", "60")
	}
	return fmt.Errorf("unknown command %q\n%s", args[0], HubServiceHelp)
}
