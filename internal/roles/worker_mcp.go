// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package roles

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/batalabs/muxd/internal/daemon"
	"github.com/batalabs/muxd/internal/mcp"
)

// WorkerMCPUsage describes `muxd worker mcp`.
const WorkerMCPUsage = `Usage: muxd worker mcp [list|allow|deny]
Review the MCP servers in this worker's project .mcp.json. They start only
after you allow the file, and any change to it asks again.

  muxd worker mcp        Show the project MCP servers and their approval (same as list)
  muxd worker mcp allow  Allow them and start them on the running worker
  muxd worker mcp deny   Don't allow them; muxd stops asking until the file changes

With a worker running, this asks that worker about its project folder.
Otherwise it uses MUXD_WORKER_WORKSPACE or the current directory.`

// workerMCPTarget is where a trust decision goes: the running worker, or
// the trust store directly when no worker runs.
type workerMCPTarget struct {
	client  *daemon.DaemonClient // nil without a running worker
	project *mcp.ProjectConfig
	running bool
	dir     string // project folder, offline only
}

// findRunningWorker returns a client for this profile's running worker.
// It is a variable so tests can point it at a test server.
var findRunningWorker = func() *daemon.DaemonClient {
	lf, err := daemon.ReadLockfile()
	if err != nil || daemon.IsLockfileStale(lf) {
		return nil
	}
	dc := daemon.NewDaemonClient(lf.Port)
	dc.SetAuthToken(lf.Token)
	return dc
}

// RunWorkerMCP runs `muxd worker mcp` and returns the process exit code.
func RunWorkerMCP(args []string, stdout, stderr io.Writer) int {
	action := "list"
	if len(args) > 0 {
		action = args[0]
	}
	if action == "-h" || action == "--help" || action == "help" {
		fmt.Fprintln(stdout, WorkerMCPUsage)
		return 0
	}
	if len(args) > 1 || (action != "list" && action != mcp.TrustAllow && action != mcp.TrustDeny) {
		fmt.Fprintln(stderr, WorkerMCPUsage)
		return 2
	}
	target, err := resolveWorkerMCPTarget()
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	if action == "list" {
		printWorkerMCP(stdout, target)
		return 0
	}
	if err := decideWorkerMCP(stdout, target, action); err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	return 0
}

func resolveWorkerMCPTarget() (workerMCPTarget, error) {
	if dc := findRunningWorker(); dc != nil {
		s, err := dc.GetMCPTrust()
		if err != nil {
			return workerMCPTarget{}, fmt.Errorf("asking the running worker: %w", err)
		}
		return workerMCPTarget{client: dc, project: s.Project, running: s.Running}, nil
	}
	dir, err := workerProjectDir()
	if err != nil {
		return workerMCPTarget{}, err
	}
	p, err := mcp.ReadProjectConfig(dir)
	if err != nil {
		return workerMCPTarget{}, err
	}
	return workerMCPTarget{project: p, dir: dir}, nil
}

// workerProjectDir is the folder a paired worker would serve from here.
func workerProjectDir() (string, error) {
	dir := os.Getenv("MUXD_WORKER_WORKSPACE")
	var err error
	if dir == "" {
		dir, err = os.Getwd()
	} else {
		dir, err = filepath.Abs(dir)
	}
	if err != nil {
		return "", fmt.Errorf("locating worker workspace: %w", err)
	}
	return dir, nil
}

func printWorkerMCP(w io.Writer, t workerMCPTarget) {
	if t.client == nil {
		fmt.Fprintf(w, "No worker is running; showing %s\n", t.dir)
	}
	p := t.project
	if p == nil || len(p.Servers) == 0 {
		fmt.Fprintln(w, "This project has no MCP servers in .mcp.json.")
		return
	}
	fmt.Fprintf(w, "Project MCP config: %s\n", cleanTerminalText(p.Path))
	fmt.Fprintf(w, "Status: %s\n\n", trustStatus(t))
	for _, s := range p.Servers {
		fmt.Fprintf(w, "  %s\n", cleanTerminalText(s.Name))
		fmt.Fprintf(w, "    %s\n", cleanTerminalText(serverTarget(s)))
		if len(s.EnvVars) > 0 {
			fmt.Fprintf(w, "    uses environment variables: %s\n", cleanTerminalText(strings.Join(s.EnvVars, ", ")))
		}
	}
	if p.Trust != mcp.TrustAllow {
		fmt.Fprintln(w, "\nRun muxd worker mcp allow to start these servers, or muxd worker mcp deny.")
	}
}

func trustStatus(t workerMCPTarget) string {
	switch t.project.Trust {
	case mcp.TrustAllow:
		if t.running {
			return "allowed, started on the worker"
		}
		return "allowed"
	case mcp.TrustDeny:
		return "not allowed"
	}
	return "waiting for approval"
}

// serverTarget is the command line or URL a server would use, unexpanded.
func serverTarget(s mcp.ServerSummary) string {
	if s.URL != "" {
		return s.URL
	}
	return strings.TrimSpace(s.Command + " " + strings.Join(s.Args, " "))
}

func decideWorkerMCP(w io.Writer, t workerMCPTarget, decision string) error {
	p := t.project
	if p == nil || len(p.Servers) == 0 {
		return errors.New("this project has no MCP servers in .mcp.json")
	}
	if t.client != nil {
		if err := t.client.DecideMCPTrust(p.Hash, decision); err != nil {
			if errors.Is(err, daemon.ErrMCPTrustStale) {
				return fmt.Errorf("%s changed while you ran this; run muxd worker mcp to review it again", p.Path)
			}
			return err
		}
	} else if err := mcp.RecordTrust(p, decision); err != nil {
		return err
	}
	switch {
	case decision == mcp.TrustDeny:
		fmt.Fprintf(w, "Not allowed: %s. muxd won't ask again until the file changes.\n", cleanTerminalText(p.Path))
		if t.running {
			fmt.Fprintln(w, "Servers already running keep running until the worker restarts.")
		}
	case t.client != nil:
		fmt.Fprintf(w, "Allowed: %s. The worker is starting its MCP servers (%d) for new turns.\n", cleanTerminalText(p.Path), len(p.Servers))
	default:
		fmt.Fprintf(w, "Allowed: %s. The servers start the next time a worker opens this project.\n", cleanTerminalText(p.Path))
	}
	return nil
}

// cleanTerminalText removes control characters, so a hostile .mcp.json
// cannot send escape sequences to the terminal.
func cleanTerminalText(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
}
