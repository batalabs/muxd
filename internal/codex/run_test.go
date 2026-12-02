// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package codex

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func fixture(t *testing.T, scenario string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestCodexFixtureProcess$")
	cmd.Env = append(os.Environ(), "MUXD_CODEX_TEST_MODE="+scenario)
	return cmd
}

func TestCodexFixtureProcess(t *testing.T) {
	switch os.Getenv("MUXD_CODEX_TEST_MODE") {
	case "success":
		fmt.Println("{\"type\":\"item.completed\",\"item\":{\"type\":\"agent_message\",\"text\":\"fixture reply\"}}")
		fmt.Println("{\"type\":\"turn.completed\",\"usage\":{\"input_tokens\":9}}")
		os.Exit(0)
	case "failed":
		fmt.Println("{\"type\":\"item.completed\",\"item\":{\"type\":\"agent_message\",\"text\":\"partial\"}}")
		fmt.Println("{\"type\":\"turn.failed\",\"error\":{\"message\":\"denied by fixture\"}}")
		os.Exit(4)
	case "malformed":
		fmt.Println("unstructured fixture output")
		os.Exit(0)
	case "tree":
		next := exec.Command(os.Args[0], "-test.run=^TestCodexFixtureProcess$")
		next.Env = append(os.Environ(), "MUXD_CODEX_TEST_MODE=descendant")
		next.Stdout = os.Stdout
		if next.Start() != nil {
			os.Exit(5)
		}
		fmt.Println("{\"type\":\"item.completed\",\"item\":{\"type\":\"agent_message\",\"text\":\"descendant started\"}}")
		_ = next.Wait()
		os.Exit(0)
	case "descendant":
		time.Sleep(8 * time.Second)
		os.Exit(0)
	}
}

func TestCommandEvents(t *testing.T) {
	for _, tt := range []struct{ scenario, output, message string }{
		{"success", "fixture reply\n", ""},
		{"failed", "partial\n", "denied by fixture"},
		{"malformed", "", "invalid JSON event"},
	} {
		t.Run(tt.scenario, func(t *testing.T) {
			var out strings.Builder
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			err := runCommand(ctx, fixture(t, tt.scenario), &out)
			if out.String() != tt.output || (tt.message == "" && err != nil) || (tt.message != "" && (err == nil || !strings.Contains(err.Error(), tt.message))) {
				t.Fatalf("unexpected output or error: %q, %v", out.String(), err)
			}
		})
	}
}

type cancelOnOutput func()

func (f cancelOnOutput) Write(p []byte) (int, error) {
	f()
	return len(p), nil
}

func TestCancelProcessTree(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	started := time.Now()
	sawChild := false
	err := runCommand(ctx, fixture(t, "tree"), cancelOnOutput(func() {
		sawChild = true
		cancel()
	}))
	if !sawChild || !errors.Is(err, context.Canceled) || time.Since(started) > 6*time.Second {
		t.Fatalf("process group did not stop promptly: started=%t, error=%v", sawChild, err)
	}
}
