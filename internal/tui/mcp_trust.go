// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"errors"
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/batalabs/muxd/internal/daemon"
	"github.com/batalabs/muxd/internal/mcp"
)

// sharedHubMCPNotice tells a shared Hub member that approval happens on the
// worker: its servers would run under the worker owner's account, so a
// member's terminal cannot approve them.
const sharedHubMCPNotice = "This project has MCP servers waiting for approval on the worker. Run `muxd worker mcp` there to review them."

// mcpTrustPrompt is a project MCP config waiting for the user's decision.
// Its fields come from the project's .mcp.json and are untrusted.
type mcpTrustPrompt struct {
	hash    string
	path    string
	servers []mcp.ServerSummary
}

// mcpTrustChoices are the dialog's numbered answers.
var mcpTrustChoices = []struct{ label, decision string }{
	{"Allow", mcp.TrustAllow},
	{"Don't allow", mcp.TrustDeny},
}

// mcpTrustMsg carries the result of checking a worker for a pending project
// MCP config.
type mcpTrustMsg struct {
	client  *daemon.DaemonClient
	pending *mcp.ProjectConfig // local worker: the config to review
	shared  bool               // shared Hub: approval waits on the worker
}

// mcpTrustDecidedMsg reports how the worker took the user's decision.
type mcpTrustDecidedMsg struct {
	decision string
	err      error
}

// checkMCPTrustCmd asks the worker whether its project MCP config waits for
// approval. Through a shared Hub the trust route is not reachable, so it
// reads the session status flag instead.
func checkMCPTrustCmd(d *daemon.DaemonClient, sessionID string, sharedHub bool) tea.Cmd {
	if d == nil {
		return nil
	}
	return func() tea.Msg {
		if sharedHub {
			st, err := d.GetSessionStatus(sessionID)
			if err != nil || !st.MCPTrustPending {
				return nil
			}
			return mcpTrustMsg{client: d, shared: true}
		}
		s, err := d.GetMCPTrust()
		if err != nil || s.Pending == nil {
			return nil
		}
		return mcpTrustMsg{client: d, pending: s.Pending}
	}
}

// handleMCPTrust opens the approval dialog for a local worker, or prints
// the notice for a shared Hub. A result for a worker the terminal has since
// left is dropped.
func (m Model) handleMCPTrust(msg mcpTrustMsg) (tea.Model, tea.Cmd) {
	if msg.client != m.Daemon {
		return m, nil
	}
	if msg.shared {
		return m, PrintToScrollback(renderWarning(sharedHubMCPNotice, m.chatWidth()))
	}
	if msg.pending == nil {
		return m, nil
	}
	m.mcpTrust = &mcpTrustPrompt{hash: msg.pending.Hash, path: msg.pending.Path, servers: msg.pending.Servers}
	m.mcpTrustChoice = 0
	return m, nil
}

// handleMCPTrustKey drives the dialog: arrows move, digits pick, Enter
// confirms, Esc closes it without a decision so it returns next launch.
func (m Model) handleMCPTrustKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	n := len(mcpTrustChoices)
	switch msg.Type {
	case tea.KeyUp, tea.KeyShiftTab:
		m.mcpTrustChoice = (m.mcpTrustChoice - 1 + n) % n
	case tea.KeyDown, tea.KeyTab:
		m.mcpTrustChoice = (m.mcpTrustChoice + 1) % n
	case tea.KeyEnter:
		return m.answerMCPTrust(mcpTrustChoices[min(m.mcpTrustChoice, n-1)].decision)
	case tea.KeyEsc:
		m.mcpTrust = nil
		return m, PrintToScrollback(renderWarning("Project MCP servers not started. muxd will ask again next time.", m.chatWidth()))
	case tea.KeyCtrlC:
		return m.handleCtrlC()
	case tea.KeyRunes:
		r := string(msg.Runes)
		if len(r) == 1 && r[0] >= '1' && int(r[0]-'0') <= n {
			return m.answerMCPTrust(mcpTrustChoices[r[0]-'1'].decision)
		}
	}
	return m, nil
}

// answerMCPTrust closes the dialog and sends the decision once.
func (m Model) answerMCPTrust(decision string) (tea.Model, tea.Cmd) {
	prompt, d := m.mcpTrust, m.Daemon
	m.mcpTrust, m.mcpTrustChoice = nil, 0
	if prompt == nil || d == nil {
		return m, nil
	}
	return m, func() tea.Msg {
		return mcpTrustDecidedMsg{decision: decision, err: d.DecideMCPTrust(prompt.hash, decision)}
	}
}

// handleMCPTrustDecided reports the outcome. When the file changed while
// the dialog was open, it checks again so the new content is reviewed.
func (m Model) handleMCPTrustDecided(msg mcpTrustDecidedMsg) (tea.Model, tea.Cmd) {
	switch {
	case errors.Is(msg.err, daemon.ErrMCPTrustStale):
		sessionID := ""
		if m.Session != nil {
			sessionID = m.Session.ID
		}
		return m, tea.Batch(
			PrintToScrollback(renderWarning("The project's .mcp.json changed while you were reviewing it. Review it again.", m.chatWidth())),
			checkMCPTrustCmd(m.Daemon, sessionID, m.hubBaseURL != ""))
	case msg.err != nil:
		return m, PrintToScrollback(m.renderError("Could not send your MCP decision to the worker: " + msg.err.Error()))
	case msg.decision == mcp.TrustAllow:
		return m, PrintToScrollback(WelcomeStyle.Render(gutterPad + "Project MCP servers allowed. They are starting on the worker and will be available to your next message."))
	}
	return m, PrintToScrollback(WelcomeStyle.Render(gutterPad + "Project MCP servers not allowed. muxd won't ask again until .mcp.json changes; run muxd worker mcp allow on the worker to allow them later."))
}

// mcpTrustText makes untrusted config text safe and single-line for the
// dialog.
func mcpTrustText(s string) string {
	return strings.Join(strings.Fields(sanitizeText(s)), " ")
}

// renderMCPTrustDialog draws the approval box in the permission dialog's
// style: the question, each server's command or URL and the environment
// variables it reads, then the numbered choices.
func renderMCPTrustDialog(p *mcpTrustPrompt, selected, width int) string {
	width = max(width, 30)
	inner := width - 4
	lines := []string{accentBoldStyle.Render("Allow this project's MCP servers?"), ""}
	lines = append(lines, "  "+dimStyle.Render(truncateRunes(mcpTrustText(p.path), inner-2)))
	var rows []string
	for _, s := range p.servers {
		rows = append(rows, "  "+toolTitleStyle.Render(truncateRunes(mcpTrustText(s.Name), inner-2)))
		target := s.URL
		if target == "" {
			target = strings.TrimSpace(s.Command + " " + strings.Join(s.Args, " "))
		}
		for _, l := range wrapPlain(mcpTrustText(target), inner-6) {
			rows = append(rows, "    "+textStyle.Render(l))
		}
		if len(s.EnvVars) > 0 {
			env := "reads " + mcpTrustText(strings.Join(s.EnvVars, ", "))
			rows = append(rows, "    "+dimStyle.Render(truncateRunes(env, inner-4)))
		}
	}
	lines = append(lines, clampRows(rows)...)
	lines = append(lines, "", textStyle.Render("These commands run on the worker with your account."))
	for i, c := range mcpTrustChoices {
		lines = append(lines, choiceLine(i, c.label, i == selected))
	}
	box := roundedBox(colAccentStrong).Width(width - 2).Render(strings.Join(lines, "\n"))
	hint := "  ↑↓ or 1-" + strconv.Itoa(len(mcpTrustChoices)) + " to choose · enter to confirm · esc to decide later"
	if ansi.StringWidth(hint) > width {
		hint = "  ↑↓ choose · enter · esc later"
	}
	return box + "\n" + TruncateToWidth(dimStyle.Render(hint), width)
}
