// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/batalabs/muxd/internal/config"
	"github.com/batalabs/muxd/internal/daemon"
	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/hub"
)

func TestAccountPickerPinsChosenWorkerAndModel(t *testing.T) {
	workers := []*hub.Node{
		{ID: "worker-1", Name: "Build", Status: hub.StatusOnline, Workspace: "/worker/one"},
		{ID: "worker-2", Name: "Build", Status: hub.StatusOnline, Workspace: "/worker/two"},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/account/nodes", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(workers)
	})
	mux.HandleFunc("GET /api/account/nodes/{id}/models", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode([]hub.AccountModel{
			{ID: "unavailable", Label: "Unavailable", Disabled: "Fixture incompatibility"},
			{ID: "hosted", Label: "Hosted model", Source: "Hub"},
		})
	})
	mux.HandleFunc("POST /api/account/nodes/{id}/api/sessions", func(w http.ResponseWriter, r *http.Request) {
		var input map[string]string
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil || input["model_id"] != "hosted" ||
			r.Header.Get("Authorization") != "Bearer fixture-session" {
			t.Error("terminal did not submit its selected model and account credential")
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"session_id": r.PathValue("id") + "-session"})
	})
	mux.HandleFunc("GET /api/account/nodes/{id}/api/sessions/{session}", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(domain.Session{ID: r.PathValue("session"), Model: "hub:hosted"})
	})
	server := httptest.NewTLSServer(mux)
	defer server.Close()
	previousTransport := http.DefaultTransport
	http.DefaultTransport = server.Client().Transport
	t.Cleanup(func() { http.DefaultTransport = previousTransport })
	m := InitialModel(daemon.NewDaemonClient(0), "test", "", "", nil, nil, false, nil, config.Preferences{}, "")
	m.SetAccountHubConnection(server.URL, "fixture-session")
	for workerIndex, worker := range workers {
		picker, _ := m.Update(m.openNodePicker()())
		m = picker.(Model)
		if workerIndex != 0 {
			picker, _ = m.handleKey(tea.KeyMsg{Type: tea.KeyDown})
			m = picker.(Model)
		}
		picker, load := m.handleKey(tea.KeyMsg{Type: tea.KeyEnter})
		m = picker.(Model)
		picker, _ = m.Update(load())
		m = picker.(Model)
		picker, _ = m.handleKey(tea.KeyMsg{Type: tea.KeyEnter})
		m = picker.(Model)
		if m.accountPicker == nil {
			t.Fatal("terminal accepted an incompatible model")
		}
		picker, _ = m.handleKey(tea.KeyMsg{Type: tea.KeyDown})
		m = picker.(Model)
		picker, start := m.handleKey(tea.KeyMsg{Type: tea.KeyEnter})
		m = picker.(Model)
		if start == nil {
			t.Fatal("selecting a model did not start a session")
		}
		picker, _ = m.Update(start())
		m = picker.(Model)
		expectedURL := server.URL + "/api/account/nodes/" + worker.ID
		if m.Session == nil || m.Session.ID != worker.ID+"-session" || m.Daemon.BaseURL() != expectedURL ||
			m.accountWorker.ID != worker.ID || m.accountModel.ID != "hosted" {
			t.Fatal("terminal did not pin a distinct session to the selected worker and model")
		}
	}
}

func TestAccountPickerStartsSessionWithoutBlocking(t *testing.T) {
	worker := &hub.Node{ID: "worker-1", Name: "Build", Status: hub.StatusOnline, Workspace: "/worker/one"}
	release := make(chan struct{})
	var creates atomic.Int64
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/account/nodes/{id}/api/sessions", func(w http.ResponseWriter, r *http.Request) {
		creates.Add(1)
		<-release
		http.Error(w, "Worker is offline or has not reported a workspace", http.StatusServiceUnavailable)
	})
	server := httptest.NewTLSServer(mux)
	defer server.Close()
	defer close(release)
	previousTransport := http.DefaultTransport
	http.DefaultTransport = server.Client().Transport
	t.Cleanup(func() { http.DefaultTransport = previousTransport })
	m := InitialModel(daemon.NewDaemonClient(0), "test", "", "", nil, nil, false, nil, config.Preferences{}, "")
	m.SetAccountHubConnection(server.URL, "fixture-session")
	m.accountPicker = &accountModelPicker{worker: worker, choices: []hub.AccountModel{{ID: "hosted", Label: "Hosted", Source: "Hub"}}}

	type keyResult struct {
		model tea.Model
		cmd   tea.Cmd
	}
	pressed := make(chan keyResult, 1)
	go func() {
		next, cmd := m.handleKey(tea.KeyMsg{Type: tea.KeyEnter})
		pressed <- keyResult{next, cmd}
	}()
	var result keyResult
	select {
	case result = <-pressed:
	case <-time.After(2 * time.Second):
		t.Fatal("choosing a model blocked the terminal while the Hub was slow")
	}
	m = result.model.(Model)
	if result.cmd == nil || m.accountPicker == nil || !m.accountPicker.starting || !strings.Contains(m.accountPicker.view(), "Starting") {
		t.Fatal("picker did not show that the session is starting")
	}
	again, repeat := m.handleKey(tea.KeyMsg{Type: tea.KeyEnter})
	m = again.(Model)
	if repeat != nil {
		t.Fatal("a second Enter started another session")
	}
	done := make(chan tea.Msg, 1)
	go func() { done <- result.cmd() }()
	release <- struct{}{}
	next, _ := m.Update(<-done)
	m = next.(Model)
	if m.Session != nil || m.accountPicker == nil || m.accountPicker.starting ||
		!strings.Contains(m.accountPicker.errorText, "offline") || creates.Load() != 1 {
		t.Fatal("offline worker error was not shown in the picker")
	}
}
