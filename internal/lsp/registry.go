// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package lsp

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// LanguageServer describes how to connect to a language server for one language.
type LanguageServer struct {
	// Language is the canonical name (e.g. "go", "typescript", "python").
	Language string
	// Binary is the executable name (must be on PATH).
	Binary string
	// InstallHint is shown to the user when the binary is not found.
	InstallHint string
	// Extensions maps file extensions (with dot) to this language.
	// Example: {".go": true, ".ts": true}
	Extensions []string
	// Aliases are alternative language names the user might type.
	Aliases []string
}

// Registry holds all known language servers.
type Registry struct {
	mu       sync.RWMutex
	servers  map[string]*LanguageServer // keyed by canonical language name
	extIndex map[string]string          // ".go" → "go"
	aliasIdx map[string]string          // "ts" → "typescript"
}

// DefaultRegistry returns a registry pre-populated with known language servers.
func DefaultRegistry() *Registry {
	r := &Registry{
		servers:  make(map[string]*LanguageServer),
		extIndex: make(map[string]string),
		aliasIdx: make(map[string]string),
	}
	for _, ls := range builtinServers {
		r.register(ls)
	}
	return r
}

// builtinServers is the built-in set of language servers.
var builtinServers = []LanguageServer{
	{
		Language:    "go",
		Binary:      "gopls",
		InstallHint: "go install golang.org/x/tools/gopls@latest",
		Extensions:  []string{".go"},
		Aliases:     []string{"golang"},
	},
	{
		Language:    "typescript",
		Binary:      "typescript-language-server",
		InstallHint: "npm install -g typescript-language-server typescript",
		Extensions:  []string{".ts", ".tsx", ".js", ".jsx", ".mts", ".cts"},
		Aliases:     []string{"ts", "js", "javascript"},
	},
	{
		Language:    "python",
		Binary:      "pylsp",
		InstallHint: "pip install python-lsp-server[all]",
		Extensions:  []string{".py", ".pyi", ".pyw"},
		Aliases:     []string{"py"},
	},
	{
		Language:    "rust",
		Binary:      "rust-analyzer",
		InstallHint: "rustup component add rust-analyzer || cargo install rust-analyzer",
		Extensions:  []string{".rs"},
		Aliases:     []string{},
	},
	{
		Language:    "c",
		Binary:      "clangd",
		InstallHint: "Install clangd from your system package manager (e.g. apt install clangd, brew install llvm)",
		Extensions:  []string{".c", ".h"},
		Aliases:     []string{},
	},
	{
		Language:    "cpp",
		Binary:      "clangd",
		InstallHint: "Install clangd from your system package manager (e.g. apt install clangd, brew install llvm)",
		Extensions:  []string{".cpp", ".cc", ".cxx", ".hpp", ".hxx"},
		Aliases:     []string{"c++", "cc"},
	},
}

// register adds a LanguageServer to the registry.
func (r *Registry) register(ls LanguageServer) {
	cp := ls // copy
	r.servers[ls.Language] = &cp
	for _, ext := range ls.Extensions {
		r.extIndex[ext] = ls.Language
	}
	for _, alias := range ls.Aliases {
		r.aliasIdx[alias] = ls.Language
	}
}

// Lookup finds a LanguageServer by language name (case-insensitive).
// Returns nil if the language is not known.
func (r *Registry) Lookup(language string) *LanguageServer {
	r.mu.RLock()
	defer r.mu.RUnlock()

	lang := strings.ToLower(strings.TrimSpace(language))
	if ls, ok := r.servers[lang]; ok {
		return ls
	}
	if canonical, ok := r.aliasIdx[lang]; ok {
		return r.servers[canonical]
	}
	return nil
}

// DetectLanguage infers the language from a file extension.
// Returns the empty string if the extension is unknown.
func (r *Registry) DetectLanguage(filename string) string {
	r.mu.RLock()
	defer r.mu.RUnlock()

	ext := strings.ToLower(filepath.Ext(filename))
	return r.extIndex[ext]
}

// Languages returns all registered language names, sorted.
func (r *Registry) Languages() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()

	names := make([]string, 0, len(r.servers))
	for name := range r.servers {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// ResolveLanguage determines which language to use, given an explicit language
// name and/or a file path. Returns the canonical language name or an error.
func (r *Registry) ResolveLanguage(language, filename string) (string, error) {
	// Explicit language wins.
	if language != "" {
		ls := r.Lookup(language)
		if ls == nil {
			return "", fmt.Errorf("unknown language %q (supported: %s)", language, strings.Join(r.Languages(), ", "))
		}
		return ls.Language, nil
	}

	// Try file extension.
	if filename != "" {
		lang := r.DetectLanguage(filename)
		if lang != "" {
			return lang, nil
		}
	}

	return "", fmt.Errorf("cannot detect language from file %q — specify the 'language' parameter (supported: %s)", filename, strings.Join(r.Languages(), ", "))
}

// CheckBinary verifies that the language server binary is installed.
func (r *Registry) CheckBinary(language string) error {
	ls := r.Lookup(language)
	if ls == nil {
		return fmt.Errorf("unknown language %q", language)
	}
	_, err := exec.LookPath(ls.Binary)
	if err != nil {
		return fmt.Errorf("%s not found for %s — install with: %s", ls.Binary, ls.Language, ls.InstallHint)
	}
	return nil
}

// IsBinaryInstalled reports whether the given binary is available in PATH.
func IsBinaryInstalled(binary string) bool {
	_, err := exec.LookPath(binary)
	return err == nil
}

// ClientManager manages persistent LSPClients per language.
type ClientManager struct {
	registry *Registry
	mu       sync.RWMutex
	clients  map[string]*LSPClient // keyed by canonical language name
	rootDir  string
}

// NewClientManager creates a manager that will create clients in the given rootDir.
func NewClientManager(registry *Registry, rootDir string) *ClientManager {
	return &ClientManager{
		registry: registry,
		clients:  make(map[string]*LSPClient),
		rootDir:  rootDir,
	}
}

// InitializeClient initializes a client with the given context.
// Separated from Get to allow the caller to control the context.
func (m *ClientManager) InitializeClient(language string, init func(*LSPClient) error) (*LSPClient, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	ls := m.registry.Lookup(language)
	if ls == nil {
		return nil, fmt.Errorf("unknown language %q", language)
	}
	canonical := ls.Language

	if client, ok := m.clients[canonical]; ok {
		return client, nil
	}

	if err := m.registry.CheckBinary(canonical); err != nil {
		return nil, err
	}

	client := NewLSPClient(ls.Binary, m.rootDir)
	if err := init(client); err != nil {
		return nil, err
	}

	m.clients[canonical] = client
	return client, nil
}

// CloseAll shuts down all managed clients.
func (m *ClientManager) CloseAll() {
	m.mu.Lock()
	defer m.mu.Unlock()

	for lang, client := range m.clients {
		_ = client.Close()
		delete(m.clients, lang)
	}
}

// ActiveLanguages returns the languages that currently have warm clients.
func (m *ClientManager) ActiveLanguages() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()

	names := make([]string, 0, len(m.clients))
	for lang := range m.clients {
		names = append(names, lang)
	}
	sort.Strings(names)
	return names
}
