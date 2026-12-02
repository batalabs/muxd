// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package permissions

import (
	"path/filepath"
	"testing"
)

func TestIsCredentialPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	project := filepath.Join(t.TempDir(), "project")

	tests := []struct {
		name string
		path string
		want bool
	}{
		{"dotenv in project", ".env", true},
		{"dotenv variant", ".env.production", true},
		{"dotenv custom variant", ".env.staging", true},
		{"dotenv example is a template", ".env.example", false},
		{"dotenv sample is a template", ".env.sample", false},
		{"nested dotenv example", ".env.local.example", false},
		{"ssh key", filepath.Join(home, ".ssh", "id_ed25519"), true},
		{"ssh directory", filepath.Join(home, ".ssh"), true},
		{"netrc", filepath.Join(home, ".netrc"), true},
		{"windows netrc", filepath.Join(home, "_netrc"), true},
		{"git credentials", filepath.Join(home, ".git-credentials"), true},
		{"kube config", filepath.Join(home, ".kube", "config"), true},
		{"docker config", filepath.Join(home, ".docker", "config.json"), true},
		{"home npmrc", filepath.Join(home, ".npmrc"), true},
		{"project npmrc", ".npmrc", false},
		{"pypirc", filepath.Join(home, ".pypirc"), true},
		{"gh hosts", filepath.Join(home, ".config", "gh", "hosts.yml"), true},
		{"gh hosts on windows", filepath.Join(home, "AppData", "Roaming", "GitHub CLI", "hosts.yml"), true},
		{"aws directory", filepath.Join(home, ".aws"), true},
		{"aws config", filepath.Join(home, ".aws", "config"), true},
		{"azure profile", filepath.Join(home, ".azure", "azureProfile.json"), true},
		{"gcloud directory", filepath.Join(home, ".config", "gcloud"), true},
		{"gcloud on windows", filepath.Join(home, "AppData", "Roaming", "gcloud", "credentials.db"), true},
		{"credentials json anywhere", "deploy/credentials.json", true},
		{"source file", "main.go", false},
		{"file outside project", filepath.Join(home, "notes.txt"), false},
		{"node_modules is readable", filepath.Join("node_modules", "x", "index.js"), false},
		{"kube directory other file", filepath.Join(home, ".kube", "cache", "x"), false},
		{"empty path", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsCredentialPath(tt.path, project); got != tt.want {
				t.Errorf("IsCredentialPath(%q) = %v, want %v", tt.path, got, tt.want)
			}
		})
	}
}

func TestIsDeniedPath_credentialsAndWriteOnly(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	tests := []struct {
		name string
		path string
		want bool
	}{
		{"credential file", filepath.Join(home, ".netrc"), true},
		{"node_modules stays write-denied", filepath.Join("node_modules", "x", "index.js"), true},
		{"git objects stay write-denied", filepath.Join(".git", "objects", "ab", "cd"), true},
		{"muxd config stays write-denied", filepath.Join(home, ".muxd", "config.json"), true},
		{"dotenv example is writable", ".env.example", false},
		{"source file", "main.go", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsDeniedPath(tt.path, "/project"); got != tt.want {
				t.Errorf("IsDeniedPath(%q) = %v, want %v", tt.path, got, tt.want)
			}
		})
	}
}

func TestCommandTouchesDenied(t *testing.T) {
	tests := []struct {
		name    string
		command string
		want    bool
	}{
		{"cat dotenv", "cat .env", true},
		{"cat netrc", "cat ~/.netrc", true},
		{"git credentials", "cat ~/.git-credentials", true},
		{"kube config", "cat ~/.kube/config", true},
		{"docker config on windows", "type %USERPROFILE%\\.docker\\config.json", true},
		{"docker config posix", "cat ~/.docker/config.json", true},
		{"npmrc", "cat ~/.npmrc", true},
		{"pypirc", "cat ~/.pypirc", true},
		{"gh hosts", "cat ~/.config/gh/hosts.yml", true},
		{"aws directory", "tar czf x.tgz ~/.aws/", true},
		{"azure directory", "ls ~/.azure/", true},
		{"gcloud directory", "ls ~/.config/gcloud/", true},
		{"go test", "go test ./...", false},
		{"aws cli", "aws s3 ls", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := commandTouchesDenied(tt.command); got != tt.want {
				t.Errorf("commandTouchesDenied(%q) = %v, want %v", tt.command, got, tt.want)
			}
		})
	}
}
