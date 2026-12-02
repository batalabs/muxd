// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package mcp

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// MCPConfig holds MCP server configuration loaded from .mcp.json files.
type MCPConfig struct {
	MCPServers map[string]ServerConfig `json:"mcpServers"`
}

// ServerConfig describes how to connect to a single MCP server.
type ServerConfig struct {
	Type    string            `json:"type"`              // "stdio" or "http"
	Command string            `json:"command,omitempty"` // stdio: executable
	Args    []string          `json:"args,omitempty"`    // stdio: arguments
	Env     map[string]string `json:"env,omitempty"`     // stdio: env vars
	URL     string            `json:"url,omitempty"`     // http: server URL
}

// userConfigDir returns the user-scope MCP config directory.
// Defaults to ~/.config/muxd/.
var userConfigDir = defaultUserConfigDir

func defaultUserConfigDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".config", "muxd")
}

// LoadResult is the MCP configuration a worker may start, plus the
// project config it found, trusted or not.
type LoadResult struct {
	// Config holds the user-scope servers and, when the user allowed the
	// project config, the project servers (which override same-named user
	// servers). Environment references are expanded.
	Config MCPConfig
	// Project is the project .mcp.json, or nil when there is none or it
	// cannot be parsed. Its servers are in Config only when Trust is
	// TrustAllow.
	Project *ProjectConfig
}

// Load reads the user-scope config (~/.config/muxd/mcp.json, always
// trusted) and the project-scope config (.mcp.json in cwd). Project servers
// start, and their ${VAR} references expand, only when the user has allowed
// that exact file content; see RecordTrust.
func Load(cwd string) (LoadResult, error) {
	res := LoadResult{Config: MCPConfig{MCPServers: map[string]ServerConfig{}}}

	if userDir := userConfigDir(); userDir != "" {
		if cfg, err := loadConfigFile(filepath.Join(userDir, "mcp.json")); err == nil {
			for name, sc := range cfg.MCPServers {
				exp, err := expandServer(name, sc)
				if err != nil {
					return LoadResult{}, err
				}
				res.Config.MCPServers[name] = exp
			}
		}
	}

	// A project config that cannot be read or parsed contributes nothing,
	// as before trust existed.
	project, err := ReadProjectConfig(cwd)
	if err != nil || project == nil {
		return res, nil
	}
	res.Project = project
	if project.Trust != TrustAllow {
		return res, nil
	}
	trusted, err := project.Expanded()
	if err != nil {
		return LoadResult{}, err
	}
	for name, sc := range trusted.MCPServers {
		res.Config.MCPServers[name] = sc
	}
	return res, nil
}

// LoadMCPConfig returns the servers a worker in cwd may start: user-scope
// servers plus project servers the user allowed.
func LoadMCPConfig(cwd string) (MCPConfig, error) {
	res, err := Load(cwd)
	return res.Config, err
}

func loadConfigFile(path string) (MCPConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return MCPConfig{}, err
	}
	var cfg MCPConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return MCPConfig{}, fmt.Errorf("parsing %s: %w", path, err)
	}
	if cfg.MCPServers == nil {
		cfg.MCPServers = map[string]ServerConfig{}
	}
	return cfg, nil
}

func validateServerConfig(name string, sc ServerConfig) error {
	switch sc.Type {
	case "stdio", "":
		if sc.Command == "" {
			return fmt.Errorf("MCP server %q: stdio type requires 'command'", name)
		}
	case "http":
		if sc.URL == "" {
			return fmt.Errorf("MCP server %q: http type requires 'url'", name)
		}
	default:
		return fmt.Errorf("MCP server %q: unknown type %q (expected 'stdio' or 'http')", name, sc.Type)
	}
	return nil
}

// envVarPattern matches ${VAR} and ${VAR:-default}.
var envVarPattern = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)(?::-([^}]*))?\}`)

// lookupEnvFunc returns (value, exists) for an environment variable.
// Override in tests to control the environment.
var lookupEnvFunc = os.LookupEnv

// expandEnvVars replaces ${VAR} and ${VAR:-default} patterns with values.
func expandEnvVars(s string) string {
	return envVarPattern.ReplaceAllStringFunc(s, func(match string) string {
		groups := envVarPattern.FindStringSubmatch(match)
		if len(groups) < 2 {
			return match
		}
		varName := groups[1]
		defaultVal := ""
		if len(groups) >= 3 {
			defaultVal = groups[2]
		}
		val, exists := lookupEnvFunc(varName)
		if exists {
			return val
		}
		return strings.TrimSpace(defaultVal)
	})
}
