// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package config

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestLogger_Levels(t *testing.T) {
	tests := []struct {
		name        string
		log         func(l *Logger)
		wantFile    string
		wantForward string // "" means nothing is forwarded to the Hub
	}{
		{"Printf forwards an info line", func(l *Logger) { l.Printf("server starting on %s", "x") }, "server starting on x", "info:server starting on x"},
		{"Warnf forwards a warn line", func(l *Logger) { l.Warnf("retry: %s", "timeout") }, "[warn] retry: timeout", "warn:retry: timeout"},
		{"Errorf forwards an error line", func(l *Logger) { l.Errorf("API error: %v", "boom") }, "[error] API error: boom", "error:API error: boom"},
		{"Debugf stays in the local log", func(l *Logger) { l.Debugf("BuildSystemPrompt: mode=%s", "agent") }, "[debug] BuildSystemPrompt: mode=agent", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f, err := os.Create(filepath.Join(t.TempDir(), "muxd.log"))
			if err != nil {
				t.Fatal(err)
			}
			var mu sync.Mutex
			var forwarded []string
			l := &Logger{file: f}
			l.SetForwarder(func(level, message string) {
				mu.Lock()
				defer mu.Unlock()
				forwarded = append(forwarded, level+":"+message)
			})
			tc.log(l)
			l.Close()

			data, err := os.ReadFile(f.Name())
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(data), tc.wantFile) {
				t.Errorf("log file = %q, want it to contain %q", data, tc.wantFile)
			}
			want := 0
			if tc.wantForward != "" {
				want = 1
			}
			deadline := time.Now().Add(2 * time.Second)
			for {
				mu.Lock()
				got := append([]string(nil), forwarded...)
				mu.Unlock()
				if len(got) >= want || time.Now().After(deadline) {
					if len(got) != want || (want == 1 && got[0] != tc.wantForward) {
						t.Errorf("forwarded = %q, want %q", got, tc.wantForward)
					}
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
		})
	}
}

func TestLogger_DebugfWithoutFile(t *testing.T) {
	var l Logger
	l.Debugf("no file %d", 1) // must not panic
}

func TestLogger_SetForwarderWhileLogging(t *testing.T) {
	var l Logger
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 200; i++ {
			l.Printf("line %d", i)
		}
	}()
	for i := 0; i < 200; i++ {
		if i%2 == 0 {
			l.SetForwarder(func(string, string) {})
		} else {
			l.SetForwarder(nil)
		}
	}
	<-done
}
