// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

// muxd starts the terminal, Hub, and worker roles from one executable.
package main

import (
	"flag"
	"fmt"
	"os"
	"runtime/debug"
	"strings"

	"github.com/batalabs/muxd/internal/app"
	"github.com/batalabs/muxd/internal/cliui"
	"github.com/batalabs/muxd/internal/roles"
)

var version = "dev"

// resolveVersion fills in the module version for `go install` builds, which
// do not set version through -ldflags.
func resolveVersion() {
	if version != "dev" {
		return
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		v := info.Main.Version
		if i := strings.IndexByte(v, '-'); i > 0 && strings.Count(v, "-") >= 2 {
			v = v[:i] + "-dev"
		}
		version = v
	}
}

func main() {
	resolveVersion()
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "help", "-h", "-help", "--help":
			flag.CommandLine.SetOutput(os.Stdout)
			printHelp()
			return
		case "login", "logout":
			os.Exit(roles.RunAccountCLI(os.Args[1], os.Args[2:], os.Stdout, os.Stderr))
		case "hub":
			if len(os.Args) >= 3 && os.Args[2] == "reset-password" {
				if err := roles.RunHubResetPassword(os.Args[3:], os.Stdout); err != nil {
					fmt.Fprintln(os.Stderr, "error:", err)
					os.Exit(1)
				}
				return
			}
			if len(os.Args) >= 3 && os.Args[2] == "service" {
				if err := roles.RunHubService(os.Args[3:], os.Stdout); err != nil {
					fmt.Fprintln(os.Stderr, "error:", err)
					os.Exit(1)
				}
				return
			}
			if len(os.Args) >= 3 && os.Args[2] == "setup" {
				if len(os.Args) == 4 && (os.Args[3] == "-h" || os.Args[3] == "--help") {
					fmt.Println(roles.HubSetupHelp)
					return
				}
				if err := roles.RunHubSetup(os.Args[3:], os.Stdin, os.Stdout); err != nil {
					fmt.Fprintln(os.Stderr, "error:", err)
					os.Exit(1)
				}
				return
			}
			runRole("hub", roles.SharedHubHelp, func() error { return roles.RunHub(version) })
			return
		case "worker":
			if len(os.Args) >= 3 && os.Args[2] == "mcp" {
				os.Exit(roles.RunWorkerMCP(os.Args[3:], os.Stdout, os.Stderr))
			}
			if len(os.Args) >= 3 && (os.Args[2] == "join" || os.Args[2] == "config" || os.Args[2] == "forget") && !validWorkerArgs(os.Args[2:]) {
				if len(os.Args) == 4 && (os.Args[3] == "-h" || os.Args[3] == "--help") {
					fmt.Println(workerSubcommandUsage[os.Args[2]])
					return
				}
				fmt.Fprintln(os.Stderr, workerSubcommandUsage[os.Args[2]])
				os.Exit(2)
			}
			if len(os.Args) == 3 && os.Args[2] == "config" {
				if err := roles.ConfigureWorkerModels(); err != nil {
					fmt.Fprintln(os.Stderr, "error:", err)
					os.Exit(1)
				}
				return
			}
			if len(os.Args) >= 4 && os.Args[2] == "join" {
				if err := roles.JoinWorker(os.Args[3:], os.Stdin, os.Stdout); err != nil {
					fmt.Fprintln(os.Stderr, "error:", err)
					os.Exit(1)
				}
				return
			}
			if len(os.Args) == 3 && os.Args[2] == "forget" {
				if err := roles.ForgetWorker(); err != nil {
					fmt.Fprintln(os.Stderr, "error:", err)
					os.Exit(1)
				}
				return
			}
			runRole("worker", workerHelp, func() error { return roles.RunConfiguredWorker(version) })
			return
		case "setup":
			args := os.Args[2:]
			if len(args) == 1 && (args[0] == "-h" || args[0] == "--help") {
				fmt.Println(setupHelp)
				return
			}
			if _, err := roles.SetupTerminalHub(args, os.Stdin, os.Stdout, os.Stderr); err != nil {
				fmt.Fprintln(os.Stderr, "error:", err)
				os.Exit(1)
			}
			return
		case "start":
			runRole("start", "Run the built-in Hub and worker in the foreground.\nPress Ctrl+C here, or run muxd stop in another window, to stop them.",
				func() error { return roles.RunLocal(version) })
			return
		case "dashboard":
			runRole("dashboard", "Open the built-in Hub dashboard in your browser, starting the Hub if needed", roles.OpenLocalDashboard)
			return
		case "stop":
			runRole("stop", "Stop the local Hub and worker", roles.StopLocal)
			return
		}
	}
	if len(os.Args) > 1 && os.Args[1] == "run" {
		os.Exit(app.RunCommand(os.Args[2:], os.Stdout, os.Stderr))
	}
	flag.Usage = printHelp
	cfg := app.CLIConfig{}
	flag.BoolVar(&cfg.Version, "version", false, "Print version and exit")
	flag.StringVar(&cfg.Remote, "remote", "", "Connect to a shared Hub you signed in to (HTTPS URL)")
	flag.Parse()
	if flag.NArg() != 0 {
		fmt.Fprintf(os.Stderr, "error: unknown command %q; run muxd --help to see the commands\n", flag.Arg(0))
		os.Exit(2)
	}
	if !cfg.Version && cfg.Remote != "" {
		if origin, credential := roles.SavedAccountRemote(cfg.Remote); credential != "" {
			cfg.Remote, cfg.Credential = origin, credential
		}
	}
	if !cfg.Version && cfg.Remote == "" {
		target, credential, err := roles.ResolveTerminalHub()
		if err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(1)
		}
		if roles.LocalTerminalHub(target) {
			ready, err := roles.EnsureLocal(target)
			if err != nil {
				fmt.Fprintln(os.Stderr, "error:", err)
				os.Exit(1)
			}
			if !ready {
				return
			}
		} else {
			cfg.Remote, cfg.Credential = target, credential
		}
	}

	if err := app.Run(version, cfg); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func printHelp() {
	out := flag.CommandLine.Output()
	theme := cliui.New(out)
	fmt.Fprintln(out, theme.Title.Render("muxd")+"  "+theme.Muted.Render(version))
	fmt.Fprintln(out, "Usage: muxd [--remote <hub-url>]")
	fmt.Fprintln(out, "\n"+theme.Title.Render("Terminal"))
	theme.Row(out, "muxd", "Open the terminal on the selected Hub")
	theme.Row(out, "muxd setup [<hub-address>]", "Choose a Hub by URL, IP address, or localhost")
	fmt.Fprintln(out, "\n"+theme.Title.Render("Local Hub"))
	theme.Row(out, "muxd dashboard", "Open the local Hub dashboard")
	theme.Row(out, "muxd start", "Start the local Hub and worker")
	theme.Row(out, "muxd stop", "Stop the local Hub and worker")
	fmt.Fprintln(out, "\n"+theme.Title.Render("Shared Hub"))
	theme.Row(out, "muxd login <hub-url>", "Sign in to a shared Hub")
	theme.Row(out, "muxd logout", "Revoke this terminal's Hub sign-in")
	theme.Row(out, "muxd hub", "Start a shared Hub (see muxd hub --help for setup)")
	theme.Row(out, "muxd hub setup", "Choose the shared Hub's address and TLS mode (LAN, VPN or proxy)")
	theme.Row(out, "muxd hub service", "Run the shared Hub in the background with systemd (Linux)")
	theme.Row(out, "muxd worker join <hub-url>", "Pair this computer as a worker with a one-time code")
	theme.Row(out, "muxd worker", "Start a paired worker from its project directory")
	theme.Row(out, "muxd worker config", "Configure this worker's own model")
	theme.Row(out, "muxd worker mcp", "Review and allow this project's MCP servers")
	fmt.Fprintln(out, "\n"+theme.Title.Render("Codex integration"))
	theme.Row(out, "muxd run --help", "Run a single read-only Codex prompt")
	fmt.Fprintln(out, "\n"+theme.Title.Render("Options"))
	theme.Row(out, "--remote <hub-url>", "Connect to a shared Hub you signed in to, for this launch")
	theme.Row(out, "--version", "Print the installed version")
}

const setupHelp = `Usage: muxd setup [<hub-address>]
Choose the Hub this terminal connects to.

  muxd setup localhost              Use the built-in Hub on this computer
  muxd setup https://hub.example    Use a shared Hub; approve sign-in in your browser

Without an address, muxd prompts for a Hub URL, IP address, or localhost.`

const workerHelp = `Run a paired worker in the foreground. Tools run and project files
live on this computer. Start it from the project directory, or set
MUXD_WORKER_WORKSPACE.

  muxd worker join <hub-url>  Pair with a Hub using a one-time code
  muxd worker config          Configure this worker's own model
  muxd worker forget          Remove the saved worker credential
  muxd worker mcp             Review and allow the project's MCP servers`

var workerSubcommandUsage = map[string]string{
	"join":   "Usage: muxd worker join <hub-url>\nPair this computer with a Hub. Create the one-time code under Worker access in the Hub dashboard.",
	"config": "Usage: muxd worker config\nConfigure this worker's own model.",
	"forget": "Usage: muxd worker forget\nRemove the saved worker credential.",
}

// validWorkerArgs reports whether args (starting at the worker subcommand)
// have the shape that subcommand accepts.
func validWorkerArgs(args []string) bool {
	switch args[0] {
	case "join":
		return len(args) >= 2 && len(args) <= 5 && !strings.HasPrefix(args[1], "-") // <hub-url> [--fingerprint <sha256>] [--repin]
	default:
		return len(args) == 1
	}
}

func runRole(name, description string, start func() error) {
	flags := flag.NewFlagSet("muxd "+name, flag.ExitOnError)
	flags.Usage = func() { fmt.Fprintf(flags.Output(), "Usage: muxd %s\n%s\n", name, description) }
	_ = flags.Parse(os.Args[2:])
	if flags.NArg() != 0 {
		flags.Usage()
		os.Exit(2)
	}
	if err := start(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}
