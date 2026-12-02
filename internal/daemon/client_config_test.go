// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package daemon

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDaemonClientGetConfig(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		fmt.Fprint(w, `{"footer_tokens":true,"footer_cost":true}`)
	}))
	defer ts.Close()

	client := NewDaemonClient(0)
	client.SetBaseURL(ts.URL)

	prefs, err := client.GetConfig()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !prefs.FooterTokens {
		t.Error("expected FooterTokens=true")
	}
}

func TestDaemonClientSetConfig(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		fmt.Fprint(w, `{"status":"ok","message":"Set model = gpt-4o"}`)
	}))
	defer ts.Close()

	client := NewDaemonClient(0)
	client.SetBaseURL(ts.URL)

	msg, err := client.SetConfig("model", "gpt-4o")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(msg, "gpt-4o") {
		t.Errorf("expected message about gpt-4o, got %q", msg)
	}
}

func TestDaemonClientSetConfig_error(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		fmt.Fprint(w, `{"error":"unknown key"}`)
	}))
	defer ts.Close()

	client := NewDaemonClient(0)
	client.SetBaseURL(ts.URL)

	_, err := client.SetConfig("bad.key", "value")
	if err == nil {
		t.Fatal("expected error for unknown key")
	}
}

func TestDaemonClientSetConfig_httpError(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer ts.Close()

	client := NewDaemonClient(0)
	client.SetBaseURL(ts.URL)

	_, err := client.SetConfig("model", "x")
	if err == nil {
		t.Fatal("expected HTTP error")
	}
	if !strings.Contains(err.Error(), "HTTP 502") {
		t.Fatalf("expected HTTP status in error, got: %v", err)
	}
}

func TestDaemonClientGetMCPTools(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		fmt.Fprint(w, `{"tools":["tool1","tool2"],"statuses":{"srv1":"running"}}`)
	}))
	defer ts.Close()

	client := NewDaemonClient(0)
	client.SetBaseURL(ts.URL)

	resp, err := client.GetMCPTools()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(resp.Tools) != 2 {
		t.Errorf("expected 2 tools, got %d", len(resp.Tools))
	}
	if resp.Statuses["srv1"] != "running" {
		t.Errorf("expected srv1=running, got %q", resp.Statuses["srv1"])
	}
}

func TestDaemonClientGetMCPTools_httpError(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer ts.Close()

	client := NewDaemonClient(0)
	client.SetBaseURL(ts.URL)

	_, err := client.GetMCPTools()
	if err == nil {
		t.Fatal("expected error for HTTP 500")
	}
}
