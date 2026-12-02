// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package lsp

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// startFakeClient runs the test binary as a language server and initializes a client.
func startFakeClient(t *testing.T, silent bool) *LSPClient {
	t.Helper()
	t.Setenv(fakeServerEnv, "1")
	if silent {
		t.Setenv(fakeServerSilentEnv, "1")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	client := NewLSPClient(exe, t.TempDir())
	t.Cleanup(func() {
		if client.cmd.Process != nil {
			_ = client.cmd.Process.Kill()
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := client.Initialize(ctx); err != nil {
		t.Fatalf("Initialize: %v", err)
	}
	return client
}

func TestLSPClient_callHonorsContext(t *testing.T) {
	tests := []struct {
		name    string
		ctx     func() (context.Context, context.CancelFunc)
		wantErr error
	}{
		{
			name: "deadline while the server is silent",
			ctx: func() (context.Context, context.CancelFunc) {
				return context.WithTimeout(context.Background(), 200*time.Millisecond)
			},
			wantErr: context.DeadlineExceeded,
		},
		{
			name: "already cancelled",
			ctx: func() (context.Context, context.CancelFunc) {
				ctx, cancel := context.WithCancel(context.Background())
				cancel()
				return ctx, cancel
			},
			wantErr: context.Canceled,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			client := startFakeClient(t, true)
			ctx, cancel := tc.ctx()
			defer cancel()
			done := make(chan error, 1)
			go func() {
				_, err := client.Definition(ctx, "main.go", 1, 1)
				done <- err
			}()
			select {
			case err := <-done:
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("Definition error = %v, want %v", err, tc.wantErr)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("Definition ignored its context and is still blocked")
			}
			closed := make(chan error, 1)
			go func() { closed <- client.Close() }()
			select {
			case <-closed:
			case <-time.After(10 * time.Second):
				t.Fatal("Close blocked after a cancelled call")
			}
		})
	}
}

func TestLSPClient_usableAfterCancelledCall(t *testing.T) {
	client := startFakeClient(t, false)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := client.Hover(ctx, "main.go", 1, 1); !errors.Is(err, context.Canceled) {
		t.Fatalf("Hover with cancelled ctx = %v, want context.Canceled", err)
	}
	if _, err := client.Definition(context.Background(), "main.go", 1, 1); err != nil {
		t.Fatalf("Definition after a cancelled call: %v", err)
	}
	if err := client.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestReadResponse_contentLength(t *testing.T) {
	tests := []struct {
		name    string
		length  int
		wantErr string
	}{
		{"just over the cap", maxMessageBytes + 1, "exceeds"},
		{"huge", 1 << 40, "exceeds"},
		{"negative", -5, "Content-Length"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			raw := fmt.Sprintf("Content-Length: %d\r\n\r\n{}", tc.length)
			c := &LSPClient{stdout: bufio.NewReader(strings.NewReader(raw))}
			_, err := c.readResponse()
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("readResponse error = %v, want it to mention %q", err, tc.wantErr)
			}
		})
	}
}
