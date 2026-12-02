// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package mcp

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
)

// ProjectConfigName is the project-scope MCP config file in a worker's
// project folder.
const ProjectConfigName = ".mcp.json"

// ServerSummary describes one project MCP server for review. It carries the
// names of the environment variables the file references, never their
// values, and the command and URL exactly as written.
type ServerSummary struct {
	Name    string   `json:"name"`
	Type    string   `json:"type,omitempty"`
	Command string   `json:"command,omitempty"`
	Args    []string `json:"args,omitempty"`
	URL     string   `json:"url,omitempty"`
	EnvVars []string `json:"env_vars,omitempty"`
}

// ProjectConfig is a project's .mcp.json with its trust state. The file
// comes from the project, which may be an untrusted clone, so none of its
// servers start and none of its ${VAR} references expand until the user
// allows this exact content.
type ProjectConfig struct {
	Path    string          `json:"path"`
	Hash    string          `json:"hash"`
	Trust   string          `json:"trust,omitempty"` // "", TrustAllow or TrustDeny
	Servers []ServerSummary `json:"servers"`

	cfg MCPConfig
}

// ReadProjectConfig reads dir/.mcp.json and looks up its trust decision. It
// returns nil and no error when the file does not exist.
func ReadProjectConfig(dir string) (*ProjectConfig, error) {
	if dir == "" {
		return nil, nil
	}
	path := filepath.Join(dir, ProjectConfigName)
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}
	var cfg MCPConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", path, err)
	}
	if cfg.MCPServers == nil {
		cfg.MCPServers = map[string]ServerConfig{}
	}
	p := &ProjectConfig{Path: path, Hash: HashConfig(data), cfg: cfg}
	p.Trust = lookupTrust(path, p.Hash)
	p.Servers = summarize(cfg)
	return p, nil
}

// Pending reports whether the config still needs a decision from the user.
func (p *ProjectConfig) Pending() bool {
	return p != nil && p.Trust == "" && len(p.Servers) > 0
}

// Expanded returns the config's servers with ${VAR} references expanded and
// validated. Call it only for a config the user allowed.
func (p *ProjectConfig) Expanded() (MCPConfig, error) {
	out := MCPConfig{MCPServers: make(map[string]ServerConfig, len(p.cfg.MCPServers))}
	for name, sc := range p.cfg.MCPServers {
		exp, err := expandServer(name, sc)
		if err != nil {
			return MCPConfig{}, err
		}
		out.MCPServers[name] = exp
	}
	return out, nil
}

// expandServer copies sc with environment references expanded, so the
// unexpanded original stays untouched, and validates the result.
func expandServer(name string, sc ServerConfig) (ServerConfig, error) {
	sc.Command = expandEnvVars(sc.Command)
	sc.URL = expandEnvVars(sc.URL)
	args := make([]string, len(sc.Args))
	for i, arg := range sc.Args {
		args[i] = expandEnvVars(arg)
	}
	sc.Args = args
	if sc.Env != nil {
		env := make(map[string]string, len(sc.Env))
		for k, v := range sc.Env {
			env[k] = expandEnvVars(v)
		}
		sc.Env = env
	}
	if err := validateServerConfig(name, sc); err != nil {
		return ServerConfig{}, err
	}
	return sc, nil
}

// summarize lists the servers in name order with the variables each one
// references.
func summarize(cfg MCPConfig) []ServerSummary {
	out := make([]ServerSummary, 0, len(cfg.MCPServers))
	for name, sc := range cfg.MCPServers {
		out = append(out, ServerSummary{
			Name: name, Type: sc.Type, Command: sc.Command, Args: slices.Clone(sc.Args),
			URL: sc.URL, EnvVars: referencedEnvVars(sc),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// referencedEnvVars returns the sorted, unique names of the ${VAR}
// references in a server's command, arguments, URL and env values.
func referencedEnvVars(sc ServerConfig) []string {
	fields := append([]string{sc.Command, sc.URL}, sc.Args...)
	for _, v := range sc.Env {
		fields = append(fields, v)
	}
	seen := map[string]bool{}
	var names []string
	for _, f := range fields {
		for _, m := range envVarPattern.FindAllStringSubmatch(f, -1) {
			if !seen[m[1]] {
				seen[m[1]] = true
				names = append(names, m[1])
			}
		}
	}
	sort.Strings(names)
	return names
}
