// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package roles

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/batalabs/muxd/internal/cliui"
	"github.com/batalabs/muxd/internal/store"
)

// errStopDeclined is returned when the owner chooses not to stop running turns.
var errStopDeclined = errors.New("left the Hub running; nothing was changed")

// maxListedTurns caps how many running sessions the warning names.
const maxListedTurns = 5

// runningTurns reads, from the worker's database, the sessions with a turn
// that the process pid is running.
func runningTurns(pid int) ([]string, error) {
	st, err := store.OpenStore()
	if err != nil {
		return nil, err
	}
	defer st.Close()
	return st.RunningTitles(pid)
}

// confirmFromStdin asks question on out and reads the answer from stdin.
// Only "y" or "yes" agree; no answer (no terminal, end of input) does not.
func confirmFromStdin(out io.Writer) func(string) bool {
	return func(question string) bool {
		fmt.Fprint(out, question)
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil && line == "" {
			fmt.Fprintln(out)
			return false
		}
		answer := strings.ToLower(strings.TrimSpace(line))
		return answer == "y" || answer == "yes"
	}
}

// allowStop checks whether stopping the running service would end turns in
// progress. The Hub's own worker runs inside the service, so its turns are
// the ones the service process holds. It lists them and asks ("Restart
// anyway?"); with nothing running, or with --yes, it does not ask. doing
// names the action for the warning, e.g. "Restarting the Hub".
func (s hubService) allowStop(out io.Writer, doing, ask string) error {
	if s.assumeYes || s.turns == nil {
		return nil
	}
	value, err := s.run("systemctl", "--user", "show", hubServiceName, "-p", "MainPID", "--value")
	pid, convErr := strconv.Atoi(strings.TrimSpace(value))
	if err != nil || convErr != nil || pid <= 0 {
		return nil // not running: nothing to stop
	}
	titles, err := s.turns(pid)
	if err != nil || len(titles) == 0 {
		return nil
	}
	t := cliui.New(out)
	count, them := strconv.Itoa(len(titles))+" sessions are working", "them"
	if len(titles) == 1 {
		count, them = "1 session is working", "it"
	}
	fmt.Fprintf(out, "%s %s. %s stops %s:\n", t.Warn.Render("!"), count, doing, them)
	for i, title := range titles {
		if i == maxListedTurns {
			fmt.Fprintf(out, "    … and %d more\n", len(titles)-maxListedTurns)
			break
		}
		if title == "" {
			title = "Untitled session"
		}
		fmt.Fprintf(out, "    %s\n", title)
	}
	fmt.Fprintln(out, "  Their work so far is saved; send each one's message again afterwards.")
	if s.confirm == nil || !s.confirm("  "+ask+" anyway? [y/N] ") {
		return fmt.Errorf("%w (to go ahead without asking, add --yes)", errStopDeclined)
	}
	return nil
}
