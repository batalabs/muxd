// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// credentialFixture builds a fake home with credential files next to a
// project holding ordinary files and a .env.
func credentialFixture(t *testing.T) (home, project string) {
	t.Helper()
	root := t.TempDir()
	home = filepath.Join(root, "home")
	project = filepath.Join(root, "project")
	files := map[string]string{
		filepath.Join(home, ".aws", "credentials"):           "aws_secret_access_key = SECRET",
		filepath.Join(home, ".kube", "config"):               "token: SECRET",
		filepath.Join(home, ".netrc"):                        "machine x password SECRET",
		filepath.Join(home, "notes.txt"):                     "plain notes",
		filepath.Join(project, "main.go"):                    "package main // SECRET-free",
		filepath.Join(project, ".env"):                       "API_KEY=SECRET",
		filepath.Join(project, ".env.example"):               "API_KEY=",
		filepath.Join(project, "deploy", "credentials.json"): `{"key":"SECRET"}`,
	}
	for path, body := range files {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return home, project
}

func TestFileRead_credentialFiles(t *testing.T) {
	home, project := credentialFixture(t)
	ctx := &ToolContext{Cwd: project}
	tests := []struct {
		name    string
		path    string
		wantErr bool
	}{
		{"aws credentials", filepath.Join(home, ".aws", "credentials"), true},
		{"kube config", filepath.Join(home, ".kube", "config"), true},
		{"netrc", filepath.Join(home, ".netrc"), true},
		{"project dotenv", ".env", true},
		{"credentials json", filepath.Join("deploy", "credentials.json"), true},
		{"dotenv example", ".env.example", false},
		{"project source", "main.go", false},
		{"file outside the project", filepath.Join(home, "notes.txt"), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := fileReadTool().Execute(map[string]any{"path": tt.path}, ctx)
			if tt.wantErr {
				if err == nil || !strings.Contains(err.Error(), "holds credentials; muxd does not read it") {
					t.Fatalf("err = %v, want credential refusal (output %q)", err, out)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestFileRead_credentialSymlink(t *testing.T) {
	home, project := credentialFixture(t)
	link := filepath.Join(project, "innocent.txt")
	if err := os.Symlink(filepath.Join(home, ".netrc"), link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	_, err := fileReadTool().Execute(map[string]any{"path": link}, &ToolContext{Cwd: project})
	if err == nil || !strings.Contains(err.Error(), "holds credentials") {
		t.Fatalf("err = %v, want credential refusal", err)
	}
}

func TestReadTools_refuseCredentialTargets(t *testing.T) {
	home, project := credentialFixture(t)
	ctx := &ToolContext{Cwd: project}
	aws := filepath.Join(home, ".aws")
	tests := []struct {
		name  string
		tool  ToolDef
		input map[string]any
	}{
		{"grep a credential file", grepTool(), map[string]any{"pattern": "SECRET", "path": filepath.Join(home, ".kube", "config")}},
		{"grep a credential directory", grepTool(), map[string]any{"pattern": "SECRET", "path": aws}},
		{"glob a credential directory", globTool(), map[string]any{"pattern": "**", "path": aws}},
		{"list a credential directory", listFilesTool(), map[string]any{"path": aws}},
		{"list a credential glob", listFilesTool(), map[string]any{"path": filepath.Join(aws, "*")}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := tt.tool.Execute(tt.input, ctx)
			if err == nil || !strings.Contains(err.Error(), "holds credentials; muxd does not read it") {
				t.Fatalf("err = %v, want credential refusal (output %q)", err, out)
			}
		})
	}
}

func TestReadTools_skipCredentialEntries(t *testing.T) {
	_, project := credentialFixture(t)
	ctx := &ToolContext{Cwd: project}
	tests := []struct {
		name     string
		tool     ToolDef
		input    map[string]any
		want     string
		mustSkip string
	}{
		{"grep skips credentials.json", grepTool(), map[string]any{"pattern": "SECRET"}, "main.go", "credentials.json"},
		{"glob skips credentials.json", globTool(), map[string]any{"pattern": "**/*.json"}, "", "credentials.json"},
		{"glob without ** skips credentials.json", globTool(), map[string]any{"pattern": "deploy/*"}, "", "credentials.json"},
		{"recursive list skips credentials.json", listFilesTool(), map[string]any{"recursive": true}, "main.go", "credentials.json"},
		{"flat list skips credentials.json", listFilesTool(), map[string]any{"path": "deploy"}, "", "credentials.json"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := tt.tool.Execute(tt.input, ctx)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tt.want != "" && !strings.Contains(out, tt.want) {
				t.Errorf("output missing %q:\n%s", tt.want, out)
			}
			if strings.Contains(out, tt.mustSkip) {
				t.Errorf("output should skip %q:\n%s", tt.mustSkip, out)
			}
		})
	}
}

func TestIsCredentialFile_homeNpmrc(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skipf("no home dir: %v", err)
	}
	tests := []struct {
		name string
		path string
		want bool
	}{
		{"home npmrc", filepath.Join(home, ".npmrc"), true},
		{"project npmrc", filepath.Join(t.TempDir(), ".npmrc"), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isCredentialFile(tt.path, ""); got != tt.want {
				t.Errorf("isCredentialFile(%q) = %v, want %v", tt.path, got, tt.want)
			}
		})
	}
}
