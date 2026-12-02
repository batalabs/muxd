// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tools

import (
	"os/exec"
	"strings"
)

// secretEnvSuffixes end the names of variables that carry credentials.
var secretEnvSuffixes = []string{
	"_API_KEY", "_TOKEN", "_SECRET", "_PASSWORD",
	"_SECRET_ACCESS_KEY", "_PRIVATE_KEY",
}

// secretEnvPrefixes start the names of variables that belong to muxd or a
// model provider and have no business in a tool's child process.
var secretEnvPrefixes = []string{"MUXD_", "ANTHROPIC_", "OPENAI_"}

// toolEnv returns environ without the worker's secrets: provider keys, tokens,
// passwords and muxd's own settings. Everything else (PATH, HOME, GOPATH,
// proxy settings, ...) passes through. Names compare case-insensitively
// because Windows environment names are case-insensitive.
func toolEnv(environ []string) []string {
	kept := make([]string, 0, len(environ))
	for _, kv := range environ {
		if !isSecretEnvName(envName(kv)) {
			kept = append(kept, kv)
		}
	}
	return kept
}

// sanitizeEnv sets cmd.Env to its would-be environment minus secrets. Call it
// after cmd.Dir and any extra variables are set: cmd.Environ includes PWD for
// the working directory.
func sanitizeEnv(cmd *exec.Cmd) {
	cmd.Env = toolEnv(cmd.Environ())
}

// envName returns the name part of a NAME=value entry. Windows keeps
// per-drive entries such as "=C:=C:\dir", whose name starts with "=".
func envName(kv string) string {
	start := 0
	if strings.HasPrefix(kv, "=") {
		start = 1
	}
	if i := strings.IndexByte(kv[start:], '='); i >= 0 {
		return kv[:start+i]
	}
	return kv
}

func isSecretEnvName(name string) bool {
	upper := strings.ToUpper(name)
	for _, p := range secretEnvPrefixes {
		if strings.HasPrefix(upper, p) {
			return true
		}
	}
	for _, s := range secretEnvSuffixes {
		if strings.HasSuffix(upper, s) {
			return true
		}
	}
	return false
}
