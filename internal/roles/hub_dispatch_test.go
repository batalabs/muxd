// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package roles

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/batalabs/muxd/internal/hub"
	"github.com/batalabs/muxd/internal/tools"
)

func TestHubDispatchCallbacks(t *testing.T) {
	var gotPeersSession, gotAuth string
	var gotDispatch hub.DispatchRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		switch r.URL.Path {
		case "/api/worker/peers":
			gotPeersSession = r.URL.Query().Get("session")
			_ = json.NewEncoder(w).Encode([]hub.PeerWorker{{ID: "w-2", Name: "build-box", Status: "online", Platform: "linux",
				Arch: "amd64", Model: "native", Models: []string{"native", "hosted-1"}, Tools: []string{"bash"}}})
		case "/api/worker/dispatch":
			if err := json.NewDecoder(r.Body).Decode(&gotDispatch); err != nil {
				t.Errorf("decoding dispatch: %v", err)
			}
			if gotDispatch.Target == "offline-box" {
				http.Error(w, "Worker offline-box is offline", http.StatusServiceUnavailable)
				return
			}
			_ = json.NewEncoder(w).Encode(hub.DispatchResult{SessionID: "remote-1", WorkerID: "w-2", Worker: "build-box",
				Model: "native", Status: hub.DispatchCompleted, Text: "done", Truncated: true})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	discover, dispatch := hubDispatchCallbacks(hub.NewEnrolledNodeClient(server.URL, "worker-secret", "local-token"))

	t.Run("lists peers for the calling session", func(t *testing.T) {
		workers, err := discover(context.Background(), "session-1")
		if err != nil {
			t.Fatal(err)
		}
		if gotPeersSession != "session-1" || gotAuth != "Bearer worker-secret" {
			t.Fatalf("session %q auth %q", gotPeersSession, gotAuth)
		}
		want := tools.HubNodeInfo{ID: "w-2", Name: "build-box", Status: "online", Platform: "linux", Arch: "amd64",
			Model: "native", Models: []string{"native", "hosted-1"}, Tools: []string{"bash"}}
		if len(workers) != 1 || workers[0].Name != want.Name || strings.Join(workers[0].Models, ",") != "native,hosted-1" || workers[0].Arch != want.Arch {
			t.Fatalf("workers = %+v", workers)
		}
	})
	tests := []struct {
		name    string
		req     tools.HubDispatchRequest
		want    tools.HubDispatchResult
		wantErr string
	}{
		{name: "dispatches with the calling session", req: tools.HubDispatchRequest{SessionID: "session-1", Worker: "build-box", Prompt: "run tests", Model: "hosted-1"},
			want: tools.HubDispatchResult{Worker: "build-box", SessionID: "remote-1", Model: "native", Status: "completed", Text: "done", Truncated: true}},
		{name: "returns the Hub's refusal", req: tools.HubDispatchRequest{SessionID: "session-1", Worker: "offline-box", Prompt: "p"},
			wantErr: "Worker offline-box is offline"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := dispatch(context.Background(), tt.req)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			wantSent := hub.DispatchRequest{Session: tt.req.SessionID, Target: tt.req.Worker, Prompt: tt.req.Prompt, Model: tt.req.Model}
			if gotDispatch != wantSent {
				t.Fatalf("sent %+v, want %+v", gotDispatch, wantSent)
			}
			if got != tt.want {
				t.Fatalf("result %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestHubDispatchCallbacks_refuseUnenrolledClient(t *testing.T) {
	discover, dispatch := hubDispatchCallbacks(hub.NewNodeClient("http://127.0.0.1:1", "local", "token"))
	if _, err := discover(context.Background(), "s"); err == nil || !strings.Contains(err.Error(), "not enrolled") {
		t.Fatalf("discover error = %v", err)
	}
	if _, err := dispatch(context.Background(), tools.HubDispatchRequest{SessionID: "s", Worker: "w", Prompt: "p"}); err == nil || !strings.Contains(err.Error(), "not enrolled") {
		t.Fatalf("dispatch error = %v", err)
	}
}
