// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package lsp

import (
	"encoding/json"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
)

func parseLocations(raw json.RawMessage) ([]Location, error) {
	if raw == nil || string(raw) == "null" {
		return nil, nil
	}

	// Try array first
	var locs []lspLocation
	arrayErr := json.Unmarshal(raw, &locs)
	if arrayErr == nil {
		result := make([]Location, 0, len(locs))
		for _, l := range locs {
			result = append(result, lspLocToLoc(l))
		}
		return result, nil
	}

	// Try single location
	var single lspLocation
	if err := json.Unmarshal(raw, &single); err == nil {
		return []Location{lspLocToLoc(single)}, nil
	}

	return nil, fmt.Errorf("lsp: could not parse locations response: %w", arrayErr)
}

func lspLocToLoc(l lspLocation) Location {
	return Location{
		File:      uriToFilePath(l.URI),
		Line:      l.Range.Start.Line + 1,
		Column:    l.Range.Start.Character + 1,
		EndLine:   l.Range.End.Line + 1,
		EndColumn: l.Range.End.Character + 1,
	}
}

func parseHover(raw json.RawMessage) (*HoverInfo, error) {
	if raw == nil || string(raw) == "null" {
		return nil, nil
	}

	var hover struct {
		Contents struct {
			Kind  string `json:"kind"`
			Value string `json:"value"`
		} `json:"contents"`
	}
	if err := json.Unmarshal(raw, &hover); err != nil {
		// gopls may return string content directly
		var s string
		if err2 := json.Unmarshal(raw, &s); err2 == nil {
			return &HoverInfo{Signature: s}, nil
		}
		return nil, fmt.Errorf("lsp: parsing hover: %w", err)
	}

	return &HoverInfo{
		Signature: hover.Contents.Value,
	}, nil
}

func parseDocumentSymbols(raw json.RawMessage) ([]Symbol, error) {
	if raw == nil {
		return nil, nil
	}

	var symbols []struct {
		Name     string   `json:"name"`
		Kind     int      `json:"kind"`
		Range    lspRange `json:"range"`
		Children []struct {
			Name  string   `json:"name"`
			Kind  int      `json:"kind"`
			Range lspRange `json:"range"`
		} `json:"children,omitempty"`
	}
	if err := json.Unmarshal(raw, &symbols); err != nil {
		return nil, fmt.Errorf("lsp: parsing document symbols: %w", err)
	}

	var result []Symbol
	for _, s := range symbols {
		result = append(result, Symbol{
			Name: s.Name,
			Kind: symbolKind(s.Kind),
			Line: s.Range.Start.Line + 1,
			Col:  s.Range.Start.Character + 1,
		})
		for _, child := range s.Children {
			result = append(result, Symbol{
				Name: child.Name,
				Kind: symbolKind(child.Kind),
				Line: child.Range.Start.Line + 1,
				Col:  child.Range.Start.Character + 1,
			})
		}
	}
	return result, nil
}

func parseWorkspaceSymbols(raw json.RawMessage) ([]Symbol, error) {
	if raw == nil {
		return nil, nil
	}

	var symbols []struct {
		Name     string      `json:"name"`
		Kind     int         `json:"kind"`
		Location lspLocation `json:"location"`
	}
	if err := json.Unmarshal(raw, &symbols); err != nil {
		return nil, fmt.Errorf("lsp: parsing workspace symbols: %w", err)
	}

	result := make([]Symbol, 0, len(symbols))
	for _, s := range symbols {
		result = append(result, Symbol{
			Name: s.Name,
			Kind: symbolKind(s.Kind),
			File: uriToFilePath(s.Location.URI),
			Line: s.Location.Range.Start.Line + 1,
			Col:  s.Location.Range.Start.Character + 1,
		})
	}
	return result, nil
}

func parseDiagnosticResult(raw json.RawMessage) ([]Diagnostic, error) {
	if raw == nil {
		return nil, nil
	}

	var result struct {
		Items []struct {
			Range    lspRange `json:"range"`
			Severity int      `json:"severity"`
			Message  string   `json:"message"`
		} `json:"items"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, fmt.Errorf("lsp: parsing diagnostics: %w", err)
	}

	diags := make([]Diagnostic, 0, len(result.Items))
	for _, item := range result.Items {
		diags = append(diags, Diagnostic{
			Line:     item.Range.Start.Line + 1,
			Column:   item.Range.Start.Character + 1,
			Severity: severityString(item.Severity),
			Message:  item.Message,
		})
	}
	return diags, nil
}

func filePathToURI(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	// Windows drive paths need a leading slash (file:///C:/...); otherwise
	// the drive letter is encoded as the URI host.
	p := filepath.ToSlash(abs)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	// Use url.URL for proper encoding
	u := &url.URL{Scheme: "file", Path: p}
	return u.String()
}

func uriToFilePath(uri string) string {
	u, err := url.Parse(uri)
	if err != nil {
		return uri
	}
	p := u.Path
	// On Windows, strip leading / from file:///C:/...
	if len(p) > 2 && p[0] == '/' && p[2] == ':' {
		p = p[1:]
	}
	return p
}

func symbolKind(kind int) string {
	switch kind {
	case 1:
		return "file"
	case 2:
		return "module"
	case 3:
		return "namespace"
	case 4:
		return "package"
	case 5:
		return "class"
	case 6:
		return "method"
	case 7:
		return "property"
	case 8:
		return "field"
	case 9:
		return "constructor"
	case 10:
		return "enum"
	case 11:
		return "interface"
	case 12:
		return "function"
	case 13:
		return "variable"
	case 14:
		return "constant"
	case 23:
		return "struct"
	case 26:
		return "typeparam"
	default:
		return fmt.Sprintf("kind_%d", kind)
	}
}

func severityString(sev int) string {
	switch sev {
	case 1:
		return "error"
	case 2:
		return "warning"
	case 3:
		return "info"
	case 4:
		return "hint"
	default:
		return "info"
	}
}
