// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tools

import (
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestToolEnv(t *testing.T) {
	tests := []struct {
		name string
		kv   string
		keep bool
	}{
		{"path", "PATH=/usr/bin", true},
		{"home", "HOME=/home/u", true},
		{"windows path casing", "Path=C:\\Windows", true},
		{"windows drive entry", "=C:=C:\\work", true},
		{"go settings", "GOPATH=/go", true},
		{"proxy", "HTTPS_PROXY=http://proxy:3128", true},
		{"token-ish name without suffix", "TOKENIZER=x", true},
		{"empty value", "EMPTY=", true},
		{"anthropic key", "ANTHROPIC_API_KEY=sk-ant", false},
		{"anthropic base url", "ANTHROPIC_BASE_URL=https://x", false},
		{"openai key", "OPENAI_API_KEY=sk", false},
		{"openai org", "OPENAI_ORG_ID=org", false},
		{"other provider key", "GEMINI_API_KEY=g", false},
		{"lower case key", "brave_api_key=b", false},
		{"github token", "GITHUB_TOKEN=ghp", false},
		{"aws session token", "AWS_SESSION_TOKEN=t", false},
		{"aws secret access key", "AWS_SECRET_ACCESS_KEY=s", false},
		{"client secret", "OAUTH_CLIENT_SECRET=s", false},
		{"db password", "DB_PASSWORD=p", false},
		{"private key", "SIGNING_PRIVATE_KEY=k", false},
		{"muxd setting", "MUXD_CREDENTIAL_STORE=file", false},
		{"value with equals", "SESSION_TOKEN=a=b", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := toolEnv([]string{tt.kv})
			if kept := slices.Contains(got, tt.kv); kept != tt.keep {
				t.Errorf("toolEnv kept %q = %v, want %v", tt.kv, kept, tt.keep)
			}
		})
	}
}

func TestEnvName(t *testing.T) {
	tests := []struct{ kv, want string }{
		{"PATH=/bin", "PATH"},
		{"A=b=c", "A"},
		{"=C:=C:\\dir", "=C:"},
		{"NOVALUE", "NOVALUE"},
		{"", ""},
	}
	for _, tt := range tests {
		t.Run(tt.kv, func(t *testing.T) {
			if got := envName(tt.kv); got != tt.want {
				t.Errorf("envName(%q) = %q, want %q", tt.kv, got, tt.want)
			}
		})
	}
}

// listEnvCommand prints the child's environment.
func listEnvCommand() string {
	if runtime.GOOS == "windows" {
		return "set"
	}
	return "env"
}

func TestSpawnedTools_dropSecrets(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "sentinel-anthropic")
	t.Setenv("MUXD_TEST_SECRET_SETTING", "sentinel-muxd")
	t.Setenv("DEPLOY_TOKEN", "sentinel-token")
	t.Setenv("TOOLENV_VISIBLE", "visible-value")

	registry := NewCustomToolRegistry()
	if err := registry.Register(&CustomToolDef{Name: "envdump", Description: "dump env", Script: listEnvCommand()}); err != nil {
		t.Fatalf("registering custom tool: %v", err)
	}

	tests := []struct {
		name string
		run  func() (string, error)
	}{
		{"bash", func() (string, error) {
			return bashTool().Execute(map[string]any{"command": listEnvCommand()}, &ToolContext{Cwd: t.TempDir()})
		}},
		{"custom script tool", func() (string, error) {
			return registry.Execute("envdump", map[string]any{"token": "param-value"}, t.TempDir())
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := tt.run()
			if err != nil {
				t.Fatalf("running: %v", err)
			}
			for _, secret := range []string{"sentinel-anthropic", "sentinel-muxd", "sentinel-token"} {
				if strings.Contains(out, secret) {
					t.Errorf("child environment leaked %q", secret)
				}
			}
			if !strings.Contains(out, "visible-value") {
				t.Errorf("child environment lost an ordinary variable:\n%s", out)
			}
		})
	}

	out, err := registry.Execute("envdump", map[string]any{"token": "param-value"}, t.TempDir())
	if err != nil {
		t.Fatalf("running custom tool: %v", err)
	}
	if !strings.Contains(out, "PARAM_TOKEN=param-value") {
		t.Errorf("custom tool params must survive the filter:\n%s", out)
	}
}
