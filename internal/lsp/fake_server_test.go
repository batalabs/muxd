// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package lsp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// fakeServerEnv makes the test binary act as a minimal language server, so
// client tests can run a real subprocess without gopls installed.
const fakeServerEnv = "MUXD_LSP_FAKE_SERVER"

// fakeServerSilentEnv makes the fake server answer only initialize and
// shutdown, so other requests wait until the client gives up.
const fakeServerSilentEnv = "MUXD_LSP_FAKE_SILENT"

func TestMain(m *testing.M) {
	if os.Getenv(fakeServerEnv) == "1" {
		serveFakeLSP(os.Stdin, os.Stdout)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// serveFakeLSP answers every request with an empty result until stdin closes.
func serveFakeLSP(in io.Reader, out io.Writer) {
	r := bufio.NewReader(in)
	for {
		length := 0
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimSpace(line)
			if line == "" {
				break
			}
			if v, ok := strings.CutPrefix(line, "Content-Length:"); ok {
				length, _ = strconv.Atoi(strings.TrimSpace(v))
			}
		}
		body := make([]byte, length)
		if _, err := io.ReadFull(r, body); err != nil {
			return
		}
		var msg struct {
			ID     int    `json:"id"`
			Method string `json:"method"`
		}
		if json.Unmarshal(body, &msg) != nil || msg.ID == 0 {
			continue // notification
		}
		if os.Getenv(fakeServerSilentEnv) == "1" && msg.Method != "initialize" && msg.Method != "shutdown" {
			continue
		}
		resp := fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":null}`, msg.ID)
		fmt.Fprintf(out, "Content-Length: %d\r\n\r\n%s", len(resp), resp)
	}
}

func TestLSPClient_Initialize(t *testing.T) {
	t.Setenv(fakeServerEnv, "1")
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

	done := make(chan error, 1)
	go func() { done <- client.Initialize(context.Background()) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Initialize: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Initialize did not return; client is deadlocked")
	}

	if _, err := client.Definition(context.Background(), "main.go", 1, 1); err != nil {
		t.Fatalf("Definition after Initialize: %v", err)
	}
	if err := client.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestFilePathToURI_absolutePaths(t *testing.T) {
	tests := []struct {
		name string
		path string
		want string
	}{
		{"unix path", "/tmp/proj/main.go", "file:///tmp/proj/main.go"},
		{"windows drive path", `C:\Users\dev\proj\main.go`, "file:///C:/Users/dev/proj/main.go"},
		{"windows path with space", `C:\My Projects\main.go`, "file:///C:/My%20Projects/main.go"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if !filepath.IsAbs(tc.path) {
				t.Skipf("%q is not absolute on %s", tc.path, runtime.GOOS)
			}
			if got := filePathToURI(tc.path); got != tc.want {
				t.Fatalf("filePathToURI(%q) = %q, want %q", tc.path, got, tc.want)
			}
			if got, want := uriToFilePath(tc.want), filepath.ToSlash(tc.path); got != want {
				t.Fatalf("uriToFilePath(%q) = %q, want %q", tc.want, got, want)
			}
		})
	}
}

func TestNewLSPClient_rootURI(t *testing.T) {
	root := t.TempDir()
	client := NewLSPClient("unused", root)
	if want := filePathToURI(root); client.rootURI != want {
		t.Fatalf("rootURI = %q, want %q", client.rootURI, want)
	}
	if strings.Contains(client.rootURI, `\`) {
		t.Fatalf("rootURI %q contains a backslash", client.rootURI)
	}
}
