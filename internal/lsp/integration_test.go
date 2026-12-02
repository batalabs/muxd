// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

//go:build integration

package lsp

import (
	"context"
	"os/exec"
	"testing"
	"time"
)

func TestGoplsIntegration(t *testing.T) {
	// Skip if gopls not installed
	if _, err := exec.LookPath("gopls"); err != nil {
		t.Skip("gopls not installed — run: go install golang.org/x/tools/gopls@latest")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	// Point at muxd's own source
	client := NewLSPClient("gopls", ".")
	defer client.Close()

	if err := client.Initialize(ctx); err != nil {
		t.Fatalf("Initialize failed: %v", err)
	}

	t.Run("Definition", func(t *testing.T) {
		// Look up definition of ToolDef in tools.go
		locs, err := client.Definition(ctx, "internal/tools/tools.go", 112, 6)
		if err != nil {
			t.Fatalf("Definition error: %v", err)
		}
		if len(locs) == 0 {
			t.Fatal("Expected at least 1 definition, got 0")
		}
		t.Logf("Found definition at: %s:%d:%d", locs[0].File, locs[0].Line, locs[0].Column)
	})

	t.Run("References", func(t *testing.T) {
		// Find all references to AllTools
		locs, err := client.References(ctx, "internal/tools/tools.go", 125, 18)
		if err != nil {
			t.Fatalf("References error: %v", err)
		}
		if len(locs) == 0 {
			t.Fatal("Expected references to AllTools, got 0")
		}
		t.Logf("Found %d references to AllTools", len(locs))
		for _, l := range locs {
			t.Logf("  %s:%d:%d", l.File, l.Line, l.Column)
		}
	})

	t.Run("Hover", func(t *testing.T) {
		info, err := client.Hover(ctx, "internal/tools/tools.go", 109, 22)
		if err != nil {
			t.Fatalf("Hover error: %v", err)
		}
		if info == nil {
			t.Fatal("Expected hover info, got nil")
		}
		t.Logf("Hover: %s", info.Signature)
	})

	t.Run("DocumentSymbols", func(t *testing.T) {
		syms, err := client.DocumentSymbols(ctx, "internal/tools/tools.go")
		if err != nil {
			t.Fatalf("DocumentSymbols error: %v", err)
		}
		if len(syms) == 0 {
			t.Fatal("Expected symbols, got 0")
		}
		t.Logf("Found %d symbols:", len(syms))
		for _, s := range syms {
			t.Logf("  %s %s (line %d)", s.Kind, s.Name, s.Line)
		}
	})

	t.Run("WorkspaceSymbol", func(t *testing.T) {
		syms, err := client.WorkspaceSymbol(ctx, "ToolDef")
		if err != nil {
			t.Fatalf("WorkspaceSymbol error: %v", err)
		}
		if len(syms) == 0 {
			t.Fatal("Expected workspace symbols for ToolDef, got 0")
		}
		t.Logf("Found %d workspace symbols matching 'ToolDef'", len(syms))
	})

	t.Run("Implementation", func(t *testing.T) {
		// Find implementations of the Provider interface
		locs, err := client.Implementation(ctx, "internal/provider/provider.go", 63, 10)
		if err != nil {
			t.Fatalf("Implementation error: %v", err)
		}
		t.Logf("Found %d implementations of Provider", len(locs))
		for _, l := range locs {
			t.Logf("  %s:%d:%d", l.File, l.Line, l.Column)
		}
	})
}
