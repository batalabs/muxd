// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package app

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/batalabs/muxd/internal/codex"
	"github.com/batalabs/muxd/internal/daemon"
)

// RunCommand starts a local, read-only Codex turn.
func RunCommand(args []string, out, stderr io.Writer) int {
	flags := flag.NewFlagSet("muxd run", flag.ContinueOnError)
	flags.SetOutput(stderr)
	engine := flags.String("engine", "codex", "Local execution engine")
	workspace := flags.String("workspace", "", "Workspace directory")
	timeout := flags.Duration("timeout", 10*time.Minute, "Maximum execution time")
	direct := flags.Bool("direct", false, "Use the Codex CLI in the current process environment")
	status := flags.String("status", "", "Show a persisted daemon execution by ID")
	cancelID := flags.String("cancel", "", "Cancel an active daemon execution by ID")
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), "Usage: muxd run --engine codex --workspace <path> -- <prompt>")
		fmt.Fprintln(flags.Output(), "       muxd run --status <id> | --cancel <id>")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}

	fail := func(err error) int {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	if *status != "" || *cancelID != "" {
		if (*status != "" && *cancelID != "") || *direct || *workspace != "" || flags.NArg() != 0 {
			flags.Usage()
			return 2
		}
		client := localRunClient()
		if client == nil {
			return fail(fmt.Errorf("run muxd start before inspecting or canceling a local run"))
		}
		ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		if *cancelID != "" {
			if err := client.CancelLocalRun(ctx, *cancelID); err != nil {
				return fail(err)
			}
			return 0
		}
		run, err := client.LocalRunStatus(ctx, *status)
		if err == nil {
			err = json.NewEncoder(out).Encode(run)
		}
		if err != nil {
			return fail(err)
		}
		return 0
	}
	if *engine != "codex" || *workspace == "" || flags.NArg() == 0 || *timeout <= 0 || *timeout > time.Hour {
		flags.Usage()
		return 2
	}

	interrupt, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	prompt := strings.Join(flags.Args(), " ")
	if !*direct {
		if client := localRunClient(); client != nil {
			ctx, cancel := context.WithTimeout(interrupt, *timeout+5*time.Second)
			defer cancel()
			err := client.RunLocalCodex(ctx, *workspace, prompt, *timeout, out, func(id string) {
				fmt.Fprintln(stderr, "Run", id)
			})
			if err != nil {
				return fail(err)
			}
			return 0
		}
	}
	ctx, cancel := context.WithTimeout(interrupt, *timeout)
	defer cancel()
	if err := codex.Run(ctx, *workspace, prompt, out); err != nil {
		return fail(err)
	}
	return 0
}

func localRunClient() *daemon.DaemonClient {
	lockfile, err := daemon.ReadLockfile()
	if err != nil || lockfile.RunToken == "" || daemon.IsLockfileStale(lockfile) {
		return nil
	}
	client := daemon.NewDaemonClient(lockfile.Port)
	if address := net.ParseIP(lockfile.BindAddr); address != nil {
		if address.IsLoopback() {
			client.SetBaseURL("http://" + net.JoinHostPort(lockfile.BindAddr, fmt.Sprint(lockfile.Port)))
		} else if !address.IsUnspecified() {
			return nil
		}
	}
	client.SetAuthToken(lockfile.RunToken)
	return client
}
