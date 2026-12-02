// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"fmt"
	"net/url"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/batalabs/muxd/internal/daemon"
	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/hub"
)

type accountModelsMsg struct {
	worker  *hub.Node
	choices []hub.AccountModel
	err     error
}

// accountSessionMsg reports a session started on a worker through the Hub.
type accountSessionMsg struct {
	worker  *hub.Node
	model   hub.AccountModel
	client  *daemon.DaemonClient
	session *domain.Session
	failure string
}

type accountModelPicker struct {
	worker    *hub.Node
	choices   []hub.AccountModel
	loading   bool
	selection int
	errorText string
	// starting is set while a session is being created so a slow Hub or
	// worker cannot freeze the terminal or start a second session.
	starting bool
}

func (m Model) openAccountModels(worker *hub.Node) (tea.Model, tea.Cmd) {
	m.accountPicker = &accountModelPicker{worker: worker, loading: true}
	client := hub.NewAccountHubClient(m.hubBaseURL, m.hubToken)
	return m, func() tea.Msg {
		choices, err := client.ListAccountModels(worker.ID)
		return accountModelsMsg{worker: worker, choices: choices, err: err}
	}
}

func (p *accountModelPicker) view() string {
	var out strings.Builder
	out.WriteString(FooterHead.Render("Choose a model for " + p.worker.Name))
	out.WriteString("\n\n")
	switch {
	case p.loading:
		out.WriteString(FooterMeta.Render("Loading models…"))
	case p.starting:
		out.WriteString(FooterMeta.Render("Starting session…"))
	case p.errorText != "":
		out.WriteString(FooterMeta.Render(p.errorText))
	case len(p.choices) == 0:
		out.WriteString(FooterMeta.Render("No models configured for this worker."))
	default:
		start := max(0, p.selection-8)
		for i, model := range p.choices[start:min(start+9, len(p.choices))] {
			label := model.Label + " (" + model.Source + ")"
			if model.Disabled != "" {
				label += " · " + model.Disabled
			}
			if start+i == p.selection {
				out.WriteString(CompletionSelStyle.Render("> " + label))
			} else {
				out.WriteString(FooterMeta.Render("  " + label))
			}
			out.WriteString("\n")
		}
	}
	out.WriteString("\n")
	out.WriteString(FooterMeta.Render("↑↓ move   Enter select   Esc back"))
	return out.String()
}

func (m Model) handleAccountModelKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	picker := m.accountPicker
	switch {
	case msg.Type == tea.KeyEscape || msg.Type == tea.KeyCtrlC:
		m.accountPicker = nil
	case picker.starting:
	case keyIsUp(msg) && picker.selection > 0:
		picker.selection--
	case keyIsDown(msg) && picker.selection+1 < len(picker.choices):
		picker.selection++
	case msg.Type == tea.KeyEnter && len(picker.choices) > 0:
		model := picker.choices[picker.selection]
		if picker.worker.ID == savedModelsWorkerID {
			return m.switchSavedModel(model.ID)
		}
		if model.Disabled == "" {
			return m.connectAccountModel(picker.worker, model)
		}
	}
	return m, nil
}

func (m Model) connectAccountModel(worker *hub.Node, model hub.AccountModel) (tea.Model, tea.Cmd) {
	if m.Session != nil && m.accountWorker != nil && m.accountWorker.ID == worker.ID && m.accountModel.ID == model.ID {
		m.accountPicker = nil
		if m.nodePicker.IsActive() {
			m.nodePicker.Dismiss()
		}
		return m, nil
	}
	client := daemon.NewDaemonClient(0)
	client.SetBaseURL(m.hubBaseURL + "/api/account/nodes/" + url.PathEscape(worker.ID))
	client.SetAuthToken(m.hubToken)
	client.RestrictRedirects()
	m.accountPicker.starting, m.accountPicker.errorText = true, ""
	return m, func() tea.Msg {
		id, err := client.CreateSession(worker.Workspace, model.ID)
		if err != nil {
			return accountSessionMsg{worker: worker, model: model, failure: "Could not create session: " + err.Error()}
		}
		session, err := client.GetSession(id)
		if err != nil {
			return accountSessionMsg{worker: worker, model: model, failure: "Could not load session: " + err.Error()}
		}
		return accountSessionMsg{worker: worker, model: model, client: client, session: session}
	}
}

// handleAccountSession applies a started session unless the picker was closed
// or moved to another worker while the request was in flight.
func (m Model) handleAccountSession(msg accountSessionMsg) (tea.Model, tea.Cmd) {
	if m.accountPicker == nil || !m.accountPicker.starting || m.accountPicker.worker.ID != msg.worker.ID {
		return m, nil
	}
	m.accountPicker.starting = false
	if msg.failure != "" {
		m.accountPicker.errorText = msg.failure
		return m, nil
	}
	worker, model, client, session := msg.worker, msg.model, msg.client, msg.session
	m.accountPicker = nil
	if m.nodePicker.IsActive() {
		m.nodePicker.Dismiss()
	}
	m.Daemon, m.Session = client, session
	m.accountWorker, m.accountModel = worker, model
	m.connectedAddr, m.nodePlatform, m.nodeArch = worker.Name, worker.Platform, worker.Arch
	m.modelID, m.modelLabel = model.ID, model.Label
	m.resetNewSession()
	m.chatViewport.Append(renderWelcomeBanner(m.version))
	m.chatViewport.Append(WelcomeStyle.Render(fmt.Sprintf("Connected to worker %s in %s.", worker.Name, worker.Workspace)))
	return m, checkMCPTrustCmd(client, session.ID, true)
}
