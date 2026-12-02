// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package roles

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/batalabs/muxd/internal/hub"
)

// fakeSystemd records commands and answers them from a table keyed by the
// command line; unknown commands succeed with no output.
type fakeSystemd struct {
	calls   []string
	answers map[string]string
	fail    map[string]bool
}

func (f *fakeSystemd) run(name string, args ...string) (string, error) {
	line := strings.Join(append([]string{name}, args...), " ")
	f.calls = append(f.calls, line)
	for prefix, failed := range f.fail {
		if failed && strings.HasPrefix(line, prefix) {
			return "not allowed", errors.New("exit status 1")
		}
	}
	for prefix, answer := range f.answers {
		if strings.HasPrefix(line, prefix) {
			return answer, nil
		}
	}
	return "", nil
}

func testHubService(t *testing.T, f *fakeSystemd) hubService {
	t.Helper()
	return hubService{
		goos: "linux", unitDir: t.TempDir(), exe: "/home/me/.local/bin/muxd", workDir: "/home/me/my project",
		username: "me", run: f.run, follow: func(string, ...string) error { return nil },
	}
}

const sampleJournal = "old line\n\n  ✻ muxd hub  v1\n\n  Address       https://10.0.0.2:4097\n  Open https://10.0.0.2:4097/setup and enter this setup code: ABCD-EFGH-IJKL"

func TestHubService_Unit(t *testing.T) {
	s := testHubService(t, &fakeSystemd{})
	unit := s.unit()
	for _, want := range []string{
		`ExecStart="/home/me/.local/bin/muxd" hub`, "WorkingDirectory=/home/me/my project\n",
		"Restart=on-failure", "WantedBy=default.target", "After=network-online.target",
		"Environment=MUXD_CREDENTIAL_STORE=file",
	} {
		if !strings.Contains(unit, want) {
			t.Errorf("unit missing %q:\n%s", want, unit)
		}
	}

	t.Run("escapes systemd specifiers and never quotes WorkingDirectory", func(t *testing.T) {
		s.exe, s.workDir = "/opt/100%/muxd", "/srv/50% off"
		unit := s.unit()
		for _, want := range []string{`ExecStart="/opt/100%%/muxd" hub`, "WorkingDirectory=/srv/50%% off\n"} {
			if !strings.Contains(unit, want) {
				t.Errorf("unit missing %q:\n%s", want, unit)
			}
		}
	})
}

func TestHubService_Install(t *testing.T) {
	t.Run("writes the unit, starts it and prints the startup summary", func(t *testing.T) {
		f := &fakeSystemd{answers: map[string]string{
			"systemctl --user is-active": "active", "journalctl": sampleJournal, "loginctl show-user": "no",
		}}
		s := testHubService(t, f)
		var out bytes.Buffer
		if err := s.install(&out); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(s.unitPath()); err != nil {
			t.Fatalf("unit not written: %v", err)
		}
		calls := strings.Join(f.calls, "\n")
		for _, want := range []string{"systemctl --user daemon-reload", "systemctl --user enable muxd-hub", "systemctl --user restart muxd-hub", "loginctl enable-linger me"} {
			if !strings.Contains(calls, want) {
				t.Errorf("missing call %q in:\n%s", want, calls)
			}
		}
		got := out.String()
		if !strings.Contains(got, "setup code: ABCD-EFGH-IJKL") || strings.Contains(got, "old line") {
			t.Errorf("summary wrong:\n%s", got)
		}
	})

	t.Run("prints the sudo command when linger cannot be enabled", func(t *testing.T) {
		f := &fakeSystemd{answers: map[string]string{"systemctl --user is-active": "active"}, fail: map[string]bool{"loginctl enable-linger": true}}
		s := testHubService(t, f)
		var out bytes.Buffer
		if err := s.install(&out); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.String(), "sudo loginctl enable-linger me") {
			t.Errorf("no sudo hint:\n%s", out.String())
		}
	})

	t.Run("reports a service that does not stay up", func(t *testing.T) {
		f := &fakeSystemd{answers: map[string]string{"systemctl --user is-active": "failed", "journalctl": "address already in use"}}
		s := testHubService(t, f)
		err := s.install(&bytes.Buffer{})
		if err == nil || !strings.Contains(err.Error(), "address already in use") {
			t.Errorf("err = %v", err)
		}
	})

	t.Run("refuses without systemd", func(t *testing.T) {
		f := &fakeSystemd{fail: map[string]bool{"systemctl --user show-environment": true}}
		s := testHubService(t, f)
		if err := s.install(&bytes.Buffer{}); !errors.Is(err, errNoSystemd) {
			t.Errorf("err = %v", err)
		}
	})
}

func TestHubService_Uninstall(t *testing.T) {
	f := &fakeSystemd{}
	s := testHubService(t, f)
	if err := os.WriteFile(s.unitPath(), []byte(s.unit()), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := s.uninstall(&bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if s.installed() {
		t.Error("unit still present")
	}
	if !strings.Contains(strings.Join(f.calls, "\n"), "systemctl --user disable --now muxd-hub") {
		t.Errorf("calls: %v", f.calls)
	}
}

func TestLatestBanner(t *testing.T) {
	got := latestBanner(sampleJournal + "\nlater\n\n  ✻ muxd hub  v2\n  Address  new")
	if !strings.HasPrefix(got, "\n  ✻ muxd hub  v2\n") || strings.Contains(got, "v1") {
		t.Errorf("latestBanner = %q", got)
	}
	if latestBanner("no banner") != "no banner" {
		t.Error("logs without a banner should be returned whole")
	}

	t.Run("puts back the gaps the journal drops", func(t *testing.T) {
		journal := "  ✻ muxd hub  v1\n  Address       https://h\n  Listening on  https://h\n  Connect a device\n  muxd1:x\n" +
			"  First start: create the owner account\n  Open https://h/setup\n  Running as the muxd-hub service.\n  ✓ Worker registered"
		want := "\n  ✻ muxd hub  v1\n\n  Address       https://h\n  Listening on  https://h\n\n  Connect a device\n  muxd1:x\n\n" +
			"  First start: create the owner account\n  Open https://h/setup\n\n  Running as the muxd-hub service.\n\n  ✓ Worker registered\n"
		if got := latestBanner(journal); got != want {
			t.Errorf("latestBanner =\n%q\nwant\n%q", got, want)
		}
	})
}

func TestFinishHubSetup(t *testing.T) {
	cfg := hub.NetworkConfig{PublicOrigin: "http://10.0.0.2:4097", TLSMode: hub.TLSHTTPPrivate, Listen: "10.0.0.2:4097"}
	answers := func(input string, fixed bool) (setupPrompter, hubSetupAnswers) {
		return newSetupPrompter(strings.NewReader(input), &bytes.Buffer{}, fixed), hubSetupAnswers{set: map[string]bool{}}
	}

	t.Run("installs the service when the owner says yes", func(t *testing.T) {
		f := &fakeSystemd{answers: map[string]string{"systemctl --user is-active": "active", "loginctl show-user": "yes"}}
		s := testHubService(t, f)
		ask, a := answers("\n", false)
		var out bytes.Buffer
		if err := finishHubSetup(ask, a, &out, cfg, s); err != nil {
			t.Fatal(err)
		}
		if !s.installed() || !strings.Contains(out.String(), "muxd hub service status") {
			t.Errorf("not installed:\n%s", out.String())
		}
	})

	t.Run("prints next steps when the owner says no", func(t *testing.T) {
		s := testHubService(t, &fakeSystemd{})
		ask, a := answers("n\n", false)
		var out bytes.Buffer
		if err := finishHubSetup(ask, a, &out, cfg, s); err != nil {
			t.Fatal(err)
		}
		if s.installed() || !strings.Contains(out.String(), "Start the Hub on this computer:  muxd hub") {
			t.Errorf("unexpected:\n%s", out.String())
		}
	})

	t.Run("non-interactive setup installs only with --service", func(t *testing.T) {
		s := testHubService(t, &fakeSystemd{})
		ask, a := answers("", true)
		if err := finishHubSetup(ask, a, &bytes.Buffer{}, cfg, s); err != nil {
			t.Fatal(err)
		}
		if s.installed() {
			t.Error("installed without --service")
		}
	})

	t.Run("rewrites and restarts an installed service to apply new settings", func(t *testing.T) {
		f := &fakeSystemd{answers: map[string]string{"systemctl --user is-active": "active", "loginctl show-user": "yes"}}
		s := testHubService(t, f)
		if err := os.WriteFile(s.unitPath(), []byte("WorkingDirectory=\"/old\"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		ask, a := answers("", false)
		if err := finishHubSetup(ask, a, &bytes.Buffer{}, cfg, s); err != nil {
			t.Fatal(err)
		}
		calls := strings.Join(f.calls, "\n")
		if !strings.Contains(calls, "systemctl --user daemon-reload") || !strings.Contains(calls, "systemctl --user restart muxd-hub") {
			t.Errorf("calls: %v", f.calls)
		}
		if got, _ := os.ReadFile(s.unitPath()); string(got) != s.unit() {
			t.Errorf("broken unit not rewritten:\n%s", got)
		}
	})

	t.Run("--service without systemd is an error", func(t *testing.T) {
		s := testHubService(t, &fakeSystemd{})
		s.goos = "windows"
		ask, a := answers("", true)
		a.service = true
		if err := finishHubSetup(ask, a, &bytes.Buffer{}, cfg, s); !errors.Is(err, errNoSystemd) {
			t.Errorf("err = %v", err)
		}
	})
}
