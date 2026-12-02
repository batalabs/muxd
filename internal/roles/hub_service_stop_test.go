// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package roles

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"
)

func TestHubService_RestartAsksBeforeStoppingWork(t *testing.T) {
	tests := []struct {
		name        string
		mainPID     string
		titles      []string
		answer      bool
		yes         bool
		wantRestart bool
		wantAsked   bool
		wantErr     error
		wantOut     []string
	}{
		{name: "restarts at once with nothing running", mainPID: "4242", wantRestart: true},
		{name: "restarts at once when the service is stopped", mainPID: "0", titles: []string{"stale"}, wantRestart: true},
		{name: "lists working sessions and stops when the owner declines", mainPID: "4242", titles: []string{"Security review", ""},
			wantAsked: true, wantErr: errStopDeclined, wantOut: []string{"2 sessions are working", "Security review", "Untitled session", "--yes"}},
		{name: "restarts when the owner agrees", mainPID: "4242", titles: []string{"Security review"}, answer: true,
			wantAsked: true, wantRestart: true, wantOut: []string{"1 session is working. Restarting the Hub stops it"}},
		{name: "--yes skips the question", mainPID: "4242", titles: []string{"Security review"}, yes: true, wantRestart: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeSystemd{answers: map[string]string{"systemctl --user show muxd-hub -p MainPID": tt.mainPID, "systemctl --user is-active": "active"}}
			s := testHubService(t, f)
			if err := os.WriteFile(s.unitPath(), []byte(s.unit()), 0o644); err != nil {
				t.Fatal(err)
			}
			asked := false
			s.turns = func(pid int) ([]string, error) {
				if pid != 4242 {
					return nil, nil
				}
				return tt.titles, nil
			}
			s.confirm = func(string) bool { asked = true; return tt.answer }
			s.assumeYes = tt.yes
			var out bytes.Buffer
			err := s.restart(&out)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			restarted := strings.Contains(strings.Join(f.calls, "\n"), "systemctl --user restart muxd-hub")
			if restarted != tt.wantRestart || asked != tt.wantAsked {
				t.Fatalf("restarted=%v asked=%v; want %v %v", restarted, asked, tt.wantRestart, tt.wantAsked)
			}
			got := out.String()
			if err != nil {
				got += err.Error()
			}
			for _, want := range tt.wantOut {
				if !strings.Contains(got, want) {
					t.Errorf("output missing %q:\n%s", want, got)
				}
			}
		})
	}
}

func TestHubService_UninstallAsksBeforeStoppingWork(t *testing.T) {
	f := &fakeSystemd{answers: map[string]string{"systemctl --user show muxd-hub -p MainPID": "7"}}
	s := testHubService(t, f)
	if err := os.WriteFile(s.unitPath(), []byte(s.unit()), 0o644); err != nil {
		t.Fatal(err)
	}
	s.turns = func(int) ([]string, error) { return []string{"Report"}, nil }
	s.confirm = func(string) bool { return false }
	if err := s.uninstall(&bytes.Buffer{}); !errors.Is(err, errStopDeclined) {
		t.Fatalf("err = %v", err)
	}
	if !s.installed() || strings.Contains(strings.Join(f.calls, "\n"), "disable") {
		t.Fatal("the service was removed although the owner declined")
	}
}
