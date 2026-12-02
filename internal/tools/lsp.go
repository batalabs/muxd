// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tools

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"sync"

	"github.com/batalabs/muxd/internal/lsp"
	"github.com/batalabs/muxd/internal/provider"
)

// ---------------------------------------------------------------------------
// lsp — Multi-language code intelligence via LSP
// ---------------------------------------------------------------------------

// lspManager holds the persistent client manager for this process.
// Lazily initialized on first call, reused across tool invocations.
var (
	lspManagerOnce sync.Once
	lspManagerMu   sync.RWMutex
	lspManagerInst *lsp.ClientManager
	lspRegistry    = lsp.DefaultRegistry()
)

// getLSPManager returns the shared client manager, creating it if needed.
func getLSPManager(cwd string) *lsp.ClientManager {
	lspManagerOnce.Do(func() {
		lspManagerMu.Lock()
		lspManagerInst = lsp.NewClientManager(lspRegistry, cwd)
		lspManagerMu.Unlock()
	})
	lspManagerMu.RLock()
	mgr := lspManagerInst
	lspManagerMu.RUnlock()
	return mgr
}

// CloseLSP shuts down all active LSP server processes.
// Safe to call if no LSP operations have run (lspManagerInst is nil).
func CloseLSP() {
	lspManagerMu.RLock()
	mgr := lspManagerInst
	lspManagerMu.RUnlock()
	if mgr != nil {
		mgr.CloseAll()
	}
}

// LSPStatus returns a human-readable summary of active LSP servers and supported languages.
func LSPStatus() string {
	var b strings.Builder
	b.WriteString("LSP Code Intelligence\n\n")

	// Supported languages — check if binary is installed
	allLangs := lspRegistry.Languages()
	b.WriteString("Supported languages:\n")
	for _, lang := range allLangs {
		ls := lspRegistry.Lookup(lang)
		if ls == nil {
			continue
		}
		installed := "not installed"
		if lsp.IsBinaryInstalled(ls.Binary) {
			installed = "installed"
		}
		exts := strings.Join(ls.Extensions, ", ")
		fmt.Fprintf(&b, "  %-12s %-30s %s (%s)\n", lang, ls.Binary, installed, exts)
	}

	// Active servers
	lspManagerMu.RLock()
	mgr := lspManagerInst
	lspManagerMu.RUnlock()
	if mgr != nil {
		active := mgr.ActiveLanguages()
		if len(active) > 0 {
			b.WriteString("\nActive servers:\n")
			for _, lang := range active {
				ls := lspRegistry.Lookup(lang)
				bin := "?"
				if ls != nil {
					bin = ls.Binary
				}
				fmt.Fprintf(&b, "  %-12s %s (running)\n", lang, bin)
			}
		} else {
			b.WriteString("\nNo active servers (start one by asking the agent to use lsp on a file).\n")
		}
	} else {
		b.WriteString("\nNo active servers (start one by asking the agent to use lsp on a file).\n")
	}

	return b.String()
}

// lspTool provides multi-language code intelligence via persistent LSP connections.
func lspTool() ToolDef {
	return ToolDef{
		Spec: provider.ToolSpec{
			Name:        "lsp",
			Description: "Code intelligence via Language Server Protocol. Supports go-to-definition, references, diagnostics, hover/type info, implementation search, and symbol search. Auto-detects language from file extension. Only call once per action per turn.",
			Properties: map[string]provider.ToolProp{
				"action": {
					Type:        "string",
					Description: "Action to perform",
					Enum: []string{
						"definition",
						"references",
						"diagnostics",
						"hover",
						"implementation",
						"symbols",
						"workspace_symbol",
					},
				},
				"file": {
					Type:        "string",
					Description: "File path (absolute or relative to cwd). Required for all actions except workspace_symbol.",
				},
				"line": {
					Type:        "integer",
					Description: "Line number (1-based). Required for definition, references, hover, implementation.",
				},
				"column": {
					Type:        "integer",
					Description: "Column number (1-based, UTF-8 bytes). Required for definition, references, hover, implementation.",
				},
				"query": {
					Type:        "string",
					Description: "Search query. Required for workspace_symbol action.",
				},
				"language": {
					Type:        "string",
					Description: "Programming language (e.g. 'go', 'typescript', 'python', 'rust', 'c'). Auto-detected from file extension if omitted.",
				},
			},
			Required: []string{"action"},
		},
		Execute: executeLSP,
	}
}

// goLSPTool provides backward compatibility — delegates to lspTool with language=go.
func goLSPTool() ToolDef {
	return ToolDef{
		Spec: provider.ToolSpec{
			Name:        "go_lsp",
			Description: "Go language intelligence via gopls. Provides go-to-definition, references, diagnostics, hover/type info, implementation search, and symbol search. Only call once per action per turn.",
			Properties: map[string]provider.ToolProp{
				"action": {
					Type:        "string",
					Description: "Action to perform",
					Enum: []string{
						"definition",
						"references",
						"diagnostics",
						"hover",
						"implementation",
						"symbols",
						"workspace_symbol",
					},
				},
				"file": {
					Type:        "string",
					Description: "File path (absolute or relative to cwd). Required for all actions except workspace_symbol.",
				},
				"line": {
					Type:        "integer",
					Description: "Line number (1-based). Required for definition, references, hover, implementation.",
				},
				"column": {
					Type:        "integer",
					Description: "Column number (1-based, UTF-8 bytes). Required for definition, references, hover, implementation.",
				},
				"query": {
					Type:        "string",
					Description: "Search query. Required for workspace_symbol action.",
				},
			},
			Required: []string{"action"},
		},
		Execute: func(input map[string]any, ctx *ToolContext) (string, error) {
			// Inject language=go and delegate to the unified handler.
			copied := make(map[string]any, len(input)+1)
			for k, v := range input {
				copied[k] = v
			}
			copied["language"] = "go"
			return executeLSP(copied, ctx)
		},
	}
}

func executeLSP(input map[string]any, ctx *ToolContext) (string, error) {
	action, _ := input["action"].(string)
	if action == "" {
		return "", fmt.Errorf("action is required")
	}

	file, _ := input["file"].(string)
	line := getInt(input, "line")
	col := getInt(input, "column")
	query, _ := input["query"].(string)
	language, _ := input["language"].(string)

	// Resolve file path
	if file != "" && !filepath.IsAbs(file) {
		file = filepath.Join(ctx.Cwd, file)
	}

	// Resolve language from explicit param or file extension.
	lang, err := lspRegistry.ResolveLanguage(language, file)
	if err != nil {
		return "", err
	}

	// Validate action-specific params
	switch action {
	case "definition", "references", "hover", "implementation":
		if file == "" {
			return "", fmt.Errorf("file is required for %s", action)
		}
		if line == 0 || col == 0 {
			return "", fmt.Errorf("line and column are required for %s (got line=%d, col=%d)", action, line, col)
		}
	case "diagnostics", "symbols":
		if file == "" {
			return "", fmt.Errorf("file is required for %s", action)
		}
	case "workspace_symbol":
		if query == "" {
			return "", fmt.Errorf("query is required for workspace_symbol")
		}
	default:
		return "", fmt.Errorf("unknown action: %s (valid: definition, references, diagnostics, hover, implementation, symbols, workspace_symbol)", action)
	}

	// LSP calls honor cancellation, and some callers (the scheduler) set no context.
	callCtx := ctx.Ctx
	if callCtx == nil {
		callCtx = context.Background()
	}

	// Get or create the LSP client for this language.
	mgr := getLSPManager(ctx.Cwd)
	client, err := mgr.InitializeClient(lang, func(c *lsp.LSPClient) error {
		return c.Initialize(callCtx)
	})
	if err != nil {
		return "", err
	}

	// Dispatch to the appropriate LSP method
	switch action {
	case "definition":
		locs, err := client.Definition(callCtx, file, line, col)
		if err != nil {
			return "", err
		}
		return formatLocations("Definition", locs), nil

	case "references":
		locs, err := client.References(callCtx, file, line, col)
		if err != nil {
			return "", err
		}
		return formatLocations("References", locs), nil

	case "diagnostics":
		diags, err := client.Diagnostics(callCtx, file)
		if err != nil {
			return "", err
		}
		return formatDiagnostics(diags), nil

	case "hover":
		info, err := client.Hover(callCtx, file, line, col)
		if err != nil {
			return "", err
		}
		return formatHover(info), nil

	case "implementation":
		locs, err := client.Implementation(callCtx, file, line, col)
		if err != nil {
			return "", err
		}
		return formatLocations("Implementations", locs), nil

	case "symbols":
		syms, err := client.DocumentSymbols(callCtx, file)
		if err != nil {
			return "", err
		}
		return formatSymbols(syms), nil

	case "workspace_symbol":
		syms, err := client.WorkspaceSymbol(callCtx, query)
		if err != nil {
			return "", err
		}
		return formatSymbols(syms), nil
	}

	return "", fmt.Errorf("unhandled action: %s", action)
}

// ---------------------------------------------------------------------------
// Output formatting
// ---------------------------------------------------------------------------

func formatLocations(label string, locs []lsp.Location) string {
	if len(locs) == 0 {
		return fmt.Sprintf("No %s found.", label)
	}
	var b strings.Builder
	n := len(locs)
	if n == 1 {
		fmt.Fprintf(&b, "%s (1 result):\n", label)
	} else {
		fmt.Fprintf(&b, "%s (%d results):\n", label, n)
	}
	for _, loc := range locs {
		fmt.Fprintf(&b, "  %s:%d:%d", loc.File, loc.Line, loc.Column)
		if loc.EndLine != loc.Line || loc.EndColumn != loc.Column {
			fmt.Fprintf(&b, "-%d:%d", loc.EndLine, loc.EndColumn)
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func formatDiagnostics(diags []lsp.Diagnostic) string {
	if len(diags) == 0 {
		return "No diagnostics (clean)."
	}
	var b strings.Builder
	n := len(diags)
	if n == 1 {
		fmt.Fprintf(&b, "Diagnostics (1):\n")
	} else {
		fmt.Fprintf(&b, "Diagnostics (%d):\n", n)
	}
	for _, d := range diags {
		severity := d.Severity
		if severity == "" {
			severity = "info"
		}
		fmt.Fprintf(&b, "  %s:%d:%d [%s] %s\n", d.File, d.Line, d.Column, severity, d.Message)
	}
	return b.String()
}

func formatHover(info *lsp.HoverInfo) string {
	if info == nil {
		return "No hover info available."
	}
	var b strings.Builder
	if info.Signature != "" {
		b.WriteString(info.Signature)
	}
	if info.Doc != "" {
		if b.Len() > 0 {
			b.WriteString("\n\n")
		}
		b.WriteString(info.Doc)
	}
	if b.Len() == 0 {
		return "No hover info available."
	}
	return b.String()
}

func formatSymbols(syms []lsp.Symbol) string {
	if len(syms) == 0 {
		return "No symbols found."
	}
	var b strings.Builder
	n := len(syms)
	if n == 1 {
		fmt.Fprintf(&b, "Symbols (1 result):\n")
	} else {
		fmt.Fprintf(&b, "Symbols (%d results):\n", n)
	}
	for _, s := range syms {
		if s.File != "" {
			fmt.Fprintf(&b, "  %s %s (%s:%d:%d)\n", s.Kind, s.Name, s.File, s.Line, s.Col)
		} else {
			fmt.Fprintf(&b, "  %s %s (:%d:%d)\n", s.Kind, s.Name, s.Line, s.Col)
		}
	}
	return b.String()
}

// getInt extracts an integer from a map[string]any, handling both
// float64 (JSON default) and int types.
func getInt(input map[string]any, key string) int {
	switch v := input[key].(type) {
	case float64:
		return int(v)
	case int:
		return v
	default:
		return 0
	}
}
