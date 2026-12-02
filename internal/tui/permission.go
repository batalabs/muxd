// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/batalabs/muxd/internal/daemon"
	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/permissions"
)

// permissionPrefix starts the prompt the worker sends for a gated tool call
// (see permissions.FormatPrompt).
const permissionPrefix = "[Permission required] Allow "

// permRequest is a parsed tool-approval prompt.
type permRequest struct {
	tool   string
	fields [][2]string // key/value lines, in order
}

// permChoice is one numbered answer in the permission dialog.
type permChoice struct {
	label  string
	answer string
	// acceptEdits also lets the rest of this session's edits through
	// without asking, leaving the saved permission mode alone.
	acceptEdits bool
}

// parsePermissionPrompt recognizes a tool-approval prompt and extracts the
// tool name and its key/value details.
func parsePermissionPrompt(prompt string) (permRequest, bool) {
	if !strings.HasPrefix(prompt, permissionPrefix) {
		return permRequest{}, false
	}
	lines := strings.Split(prompt, "\n")
	req := permRequest{tool: strings.TrimSuffix(strings.TrimPrefix(lines[0], permissionPrefix), "?")}
	for _, l := range lines[1:] {
		if !strings.HasPrefix(l, "  ") {
			continue
		}
		k, v, ok := strings.Cut(strings.TrimSpace(l), ": ")
		if ok {
			req.fields = append(req.fields, [2]string{k, v})
		}
	}
	return req, true
}

func (r permRequest) field(key string) string {
	for _, f := range r.fields {
		if f[0] == key {
			return f[1]
		}
	}
	return ""
}

func (r permRequest) isEdit() bool {
	switch r.tool {
	case "file_write", "file_edit", "patch_apply":
		return true
	}
	return false
}

// title is the question at the top of the dialog.
func (r permRequest) title() string {
	switch r.tool {
	case "bash", "bash_background":
		return "Run command?"
	case "file_write":
		return "Write file?"
	case "file_edit", "patch_apply":
		return "Edit file?"
	}
	return "Allow " + toolDisplayName(r.tool) + "?"
}

// choices are the numbered answers, "No" always last.
func (r permRequest) choices() []permChoice {
	out := []permChoice{{label: "Yes", answer: "allow"}}
	if r.isEdit() {
		out = append(out, permChoice{label: "Yes, and don't ask again for edits in this session", answer: "allow", acceptEdits: true})
	}
	return append(out, permChoice{label: "No, tell muxd what to do differently", answer: "deny"})
}

// permission returns the pending tool-approval request, if any.
func (m Model) permission() (permRequest, bool) {
	if !m.pendingAsk {
		return permRequest{}, false
	}
	return parsePermissionPrompt(m.askPrompt)
}

// handlePermissionKey drives the dialog: arrows move, digits pick, Enter
// confirms, Esc answers no. Ctrl+C still stops the whole turn.
func (m Model) handlePermissionKey(req permRequest, msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	choices := req.choices()
	switch msg.Type {
	case tea.KeyUp, tea.KeyShiftTab:
		m.permChoice = (m.permChoice - 1 + len(choices)) % len(choices)
	case tea.KeyDown, tea.KeyTab:
		m.permChoice = (m.permChoice + 1) % len(choices)
	case tea.KeyEnter:
		return m.answerPermission(choices[min(m.permChoice, len(choices)-1)])
	case tea.KeyEsc:
		return m.answerPermission(choices[len(choices)-1])
	case tea.KeyCtrlC:
		return m.handleCtrlC()
	case tea.KeyRunes:
		r := string(msg.Runes)
		if len(r) == 1 && r[0] >= '1' && int(r[0]-'0') <= len(choices) {
			return m.answerPermission(choices[r[0]-'1'])
		}
	}
	return m, nil
}

// answerPermission sends the chosen answer. For "don't ask again for edits
// in this session" it first asks the worker to auto-approve edits in this
// session only; the saved mode (/permissions) stays as it is.
func (m Model) answerPermission(c permChoice) (tea.Model, tea.Cmd) {
	m.permChoice = 0
	if !c.acceptEdits {
		return m.sendAskAnswer(c.answer, "")
	}
	d := m.Daemon
	return m.resumeAsk("", func(sessionID, askID, prompt string) tea.Cmd {
		return sessionAcceptEditsCmd(d, sessionID, askID, prompt, c.answer)
	})
}

// sessionPermissionMsg reports whether the worker took the session-only
// accept-edits override. The edit itself was approved either way.
type sessionPermissionMsg struct{ err error }

// sessionAcceptEditsCmd sets the session override, then answers the ask, in
// that order, so the next edit in the turn already sees the override.
func sessionAcceptEditsCmd(d *daemon.DaemonClient, sessionID, askID, prompt, answer string) tea.Cmd {
	return func() tea.Msg {
		if d == nil {
			return nil
		}
		permErr := d.SetSessionPermissionMode(sessionID, permissions.ModeAcceptEdits)
		if err := d.SendAskResponse(sessionID, askID, answer); err != nil {
			return askSendFailedMsg{askID: askID, prompt: prompt, err: err}
		}
		return sessionPermissionMsg{err: permErr}
	}
}

// handleSessionPermission tells the user how far the approval reaches.
func (m Model) handleSessionPermission(msg sessionPermissionMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		m.appendRuntimeLog("session permissions failed: " + msg.err.Error())
		return m, PrintToScrollback(m.renderError("Approved this edit only: the worker could not skip edit approvals for this session (" + msg.err.Error() + ")."))
	}
	return m, PrintToScrollback(FooterMeta.Render("Edits are approved without asking for the rest of this session. /permissions changes the saved default."))
}

// sendAskAnswer answers the pending ask and resumes the turn. echo, when
// set, is printed to the transcript first.
func (m Model) sendAskAnswer(answer, echo string) (tea.Model, tea.Cmd) {
	d := m.Daemon
	return m.resumeAsk(echo, func(sessionID, askID, prompt string) tea.Cmd {
		return SendAskResponseCmd(d, sessionID, askID, prompt, answer)
	})
}

// resumeAsk closes the pending ask, resumes the turn and runs send, which
// delivers the answer to the worker.
func (m Model) resumeAsk(echo string, send func(sessionID, askID, prompt string) tea.Cmd) (tea.Model, tea.Cmd) {
	askID, prompt := m.pendingAskID, m.askPrompt
	sessionID := ""
	if m.Session != nil {
		sessionID = m.Session.ID
	}
	m.pendingAsk = false
	m.pendingAskID = ""
	m.askPrompt = ""
	m.setInput("")
	m.turnActive = true
	m.toolStatus = "Thinking..."
	cmds := []tea.Cmd{send(sessionID, askID, prompt), m.startThinkTick()}
	if echo != "" {
		cmds = append([]tea.Cmd{PrintToScrollback(echo)}, cmds...)
	}
	return m, tea.Batch(cmds...)
}

// questionEcho records an answered ask_user question in the transcript.
func (m Model) questionEcho(answer string) string {
	q := strings.TrimSpace(m.askPrompt)
	user := FormatMessageForScrollback(domain.TranscriptMessage{Role: "user", Content: answer}, m.chatWidth())
	if q == "" {
		return user
	}
	lines := WrapWords(q, max(20, m.chatWidth()-4))
	var b strings.Builder
	b.WriteString(accentStyle.Render(glyphBullet) + " " + textStyle.Render(lines[0]))
	for _, l := range lines[1:] {
		b.WriteString("\n  " + textStyle.Render(l))
	}
	return b.String() + "\n" + user
}

// choiceLine draws one numbered option, highlighted when selected.
func choiceLine(i int, label string, selected bool) string {
	text := fmt.Sprintf("%d. %s", i+1, label)
	if selected {
		return accentBoldStyle.Render("❯ " + text)
	}
	return mutedStyle.Render("  " + text)
}
