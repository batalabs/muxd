// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package daemon

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/batalabs/muxd/internal/agent"
	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/provider"
	"github.com/batalabs/muxd/internal/store"
)

func TestReadTurnStream(t *testing.T) {
	defer func(old time.Duration) { streamSilenceLimit = old }(streamSilenceLimit)
	streamSilenceLimit = 150 * time.Millisecond

	tests := []struct {
		name    string
		write   func(w *io.PipeWriter)
		wantErr error
	}{
		{"a turn the worker ends is not an error", func(w *io.PipeWriter) {
			io.WriteString(w, "event: delta\ndata: {\"text\":\"hi\"}\n\nevent: done\ndata: {\"status\":\"complete\"}\n\n")
			w.Close()
		}, nil},
		{"a stream that closes before the turn ends is interrupted", func(w *io.PipeWriter) {
			io.WriteString(w, "event: delta\ndata: {\"text\":\"hi\"}\n\n")
			w.Close()
		}, ErrTurnInterrupted},
		{"a stream that goes silent after keepalives is interrupted", func(w *io.PipeWriter) {
			io.WriteString(w, ": keepalive\n\n")
			// Never writes again and never closes: a dead connection.
		}, ErrTurnInterrupted},
		{"a worker without keepalives is never timed out", func(w *io.PipeWriter) {
			time.Sleep(3 * streamSilenceLimit)
			io.WriteString(w, "event: done\ndata: {}\n\n")
			w.Close()
		}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, w := io.Pipe()
			go tt.write(w)
			done := make(chan error, 1)
			go func() { done <- readTurnStream(r, func(SSEEvent) {}) }()
			select {
			case err := <-done:
				if !errors.Is(err, tt.wantErr) || (tt.wantErr == nil && err != nil) {
					t.Fatalf("err = %v, want %v", err, tt.wantErr)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("readTurnStream never returned")
			}
		})
	}
}

func TestStreamEvents_SendsKeepAlives(t *testing.T) {
	defer func(old time.Duration) { streamKeepAlive = old }(streamKeepAlive)
	streamKeepAlive = 20 * time.Millisecond
	rec := httptest.NewRecorder()
	ch := make(chan BroadcastEvent, 1)
	go func() {
		time.Sleep(120 * time.Millisecond)
		ch <- BroadcastEvent{Type: "done", Data: map[string]string{"status": "complete"}}
	}()
	streamEvents(context.Background(), rec, rec, ch)
	if body := rec.Body.String(); !strings.Contains(body, ": keepalive") || !strings.HasSuffix(body, "event: done\ndata: {\"status\":\"complete\"}\n\n") {
		t.Fatalf("stream = %q", body)
	}
}

// TestSubmit_WorkerGoneMidTurn drops the worker's connections while a turn
// runs, as a worker restart does. The terminal's Submit must return
// ErrTurnInterrupted instead of reporting the turn as finished.
func TestSubmit_WorkerGoneMidTurn(t *testing.T) {
	srv, st := newTestServer(t)
	slow := &streamingThenStuckProvider{}
	srv.SetAgentFactory(func(apiKey, modelID, modelLabel string, s *store.Store, sess *domain.Session, _ provider.Provider) *agent.Service {
		return agent.NewService(apiKey, modelID, modelLabel, s, sess, slow)
	})
	mux := http.NewServeMux()
	srv.registerRoutes(mux)
	web := httptest.NewServer(mux)
	t.Cleanup(web.Close)
	client := &DaemonClient{baseURL: web.URL, httpClient: &http.Client{Timeout: 15 * time.Second}}
	client.SetAuthToken(srv.AuthToken())
	sess, err := st.CreateSession(t.TempDir(), "model-a")
	if err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 1)
	streaming := make(chan struct{}, 1)
	go func() {
		result <- client.Submit(sess.ID, "first", nil, "", func(evt SSEEvent) {
			if evt.Type == "delta" {
				select {
				case streaming <- struct{}{}:
				default:
				}
			}
		})
	}()
	select {
	case <-streaming:
	case <-time.After(10 * time.Second):
		t.Fatal("the turn never reached the model")
	}
	web.CloseClientConnections()
	select {
	case err := <-result:
		if !errors.Is(err, ErrTurnInterrupted) {
			t.Fatalf("err = %v, want ErrTurnInterrupted", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Submit kept waiting after the worker went away")
	}
	if err := client.Cancel(sess.ID); err != nil {
		t.Logf("cancel after the test: %v", err)
	}
}

// streamingThenStuckProvider streams some text, then waits until canceled,
// like a model call that is still running when the worker goes away.
type streamingThenStuckProvider struct{}

func (p *streamingThenStuckProvider) Name() string { return "stub-stuck" }
func (p *streamingThenStuckProvider) FetchModels(string) ([]domain.APIModelInfo, error) {
	return nil, nil
}
func (p *streamingThenStuckProvider) StreamMessage(
	ctx context.Context, _, _ string,
	_ []domain.TranscriptMessage, _ []provider.ToolSpec, _ string,
	cb provider.StreamCallbacks,
) ([]domain.ContentBlock, string, provider.Usage, error) {
	if cb.OnText != nil {
		cb.OnText("working on it")
	}
	<-ctx.Done()
	return nil, "", provider.Usage{}, ctx.Err()
}
