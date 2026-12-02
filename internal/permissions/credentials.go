// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package permissions

import (
	"os"
	"path/filepath"
	"strings"
)

// credentialNames are file names that hold credentials wherever they live.
// A name also matches with any extra suffix ("id_rsa.pub", "secrets.json.bak").
var credentialNames = []string{
	"id_rsa", "id_dsa", "id_ecdsa", "id_ed25519",
	"credentials.json", "secrets.json", "secrets.yaml", "secrets.yml",
	".netrc", "_netrc", ".git-credentials", ".pypirc",
}

// credentialParts are path fragments (slash-separated, lower case) of
// credential stores. A directory fragment ends in "/" and matches the
// directory itself as well as everything below it.
var credentialParts = []string{
	"/.ssh/", "/.gnupg/", "/.aws/", "/.azure/",
	"/.config/gcloud/", "/appdata/roaming/gcloud/",
	"/.kube/config", "/.docker/config.json",
	"/.config/gh/hosts.yml", "/github cli/hosts.yml",
}

// credentialHomeFiles hold credentials only in the home directory; a project
// copy is usually plain registry configuration.
var credentialHomeFiles = []string{".npmrc"}

// credentialCommandFragments flag shell commands that mention a credential
// file. Matching is a lower-case substring test.
var credentialCommandFragments = []string{
	".env", "id_rsa", ".ssh/", "credentials.json", "secrets.json",
	".netrc", ".git-credentials", ".kube/config", ".docker/config.json",
	".npmrc", ".pypirc", "gh/hosts.yml", ".aws/", ".azure/", "gcloud/",
}

// IsCredentialPath reports whether path holds credentials (ssh keys, cloud
// CLI logins, .env files, token files) that the agent must neither read nor
// write. A relative path is resolved against cwd. Template copies such as
// .env.example and .env.sample are allowed.
func IsCredentialPath(path, cwd string) bool {
	if path == "" {
		return false
	}
	abs := absolutePath(path, cwd)
	base := strings.ToLower(filepath.Base(abs))
	if isEnvFile(base) {
		return true
	}
	for _, n := range credentialNames {
		if base == n || strings.HasPrefix(base, n+".") {
			return true
		}
	}
	// The trailing slash lets a directory fragment match the directory itself.
	lower := strings.ToLower(filepath.ToSlash(abs)) + "/"
	for _, part := range credentialParts {
		if strings.Contains(lower, part) {
			return true
		}
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		for _, name := range credentialHomeFiles {
			if strings.EqualFold(filepath.Clean(abs), filepath.Join(home, name)) {
				return true
			}
		}
	}
	return false
}

// isEnvFile reports whether a lower-case base name is a dotenv file other
// than a checked-in template.
func isEnvFile(base string) bool {
	if base != ".env" && !strings.HasPrefix(base, ".env.") {
		return false
	}
	return !strings.HasSuffix(base, ".example") && !strings.HasSuffix(base, ".sample")
}

func absolutePath(path, cwd string) string {
	abs := path
	if !filepath.IsAbs(abs) && cwd != "" {
		abs = filepath.Join(cwd, path)
	}
	if resolved, err := filepath.Abs(abs); err == nil {
		return resolved
	}
	return filepath.Clean(path)
}
