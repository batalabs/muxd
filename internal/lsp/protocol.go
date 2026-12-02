// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package lsp

import (
	"encoding/json"
)

type jsonRPCRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      int    `json:"id"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type jsonRPCNotification struct {
	JSONRPC string `json:"jsonrpc"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type jsonRPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      int             `json:"id"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *jsonRPCError   `json:"error,omitempty"`
}

type jsonRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type lspPosition struct {
	Line      int `json:"line"`      // 0-based
	Character int `json:"character"` // 0-based
}

type lspRange struct {
	Start lspPosition `json:"start"`
	End   lspPosition `json:"end"`
}

type lspLocation struct {
	URI   string   `json:"uri"`
	Range lspRange `json:"range"`
}

type lspInitializeParams struct {
	RootURI      string          `json:"rootUri"`
	Capabilities lspCapabilities `json:"capabilities"`
}

type lspCapabilities struct {
	TextDocument lspTextDocumentCapabilities `json:"textDocument"`
}

type lspTextDocumentCapabilities struct {
	Definition     lspBoolCapability               `json:"definition"`
	References     lspBoolCapability               `json:"references"`
	Hover          lspHoverCapability              `json:"hover"`
	Implementation lspBoolCapability               `json:"implementation"`
	DocumentSymbol lspDocumentSymbolCapability     `json:"documentSymbol"`
	Diagnostic     lspDiagnosticClientCapabilities `json:"diagnostic"`
}

type lspBoolCapability struct {
	DynamicRegistration bool `json:"dynamicRegistration"`
}

type lspHoverCapability struct {
	ContentFormat []string `json:"contentFormat"`
}

type lspDocumentSymbolCapability struct {
	DynamicRegistration bool `json:"dynamicRegistration"`
	HierarchicalSupport bool `json:"hierarchicalDocumentSymbolSupport"`
}

type lspDiagnosticClientCapabilities struct {
	DynamicRegistration bool `json:"dynamicRegistration"`
}

type lspTextDocumentIdentifier struct {
	URI string `json:"uri"`
}

type lspTextDocumentPositionParams struct {
	TextDocument lspTextDocumentIdentifier `json:"textDocument"`
	Position     lspPosition               `json:"position"`
}

type lspReferenceParams struct {
	TextDocument lspTextDocumentIdentifier `json:"textDocument"`
	Position     lspPosition               `json:"position"`
	Context      lspReferenceContext       `json:"context"`
}

type lspReferenceContext struct {
	IncludeDeclaration bool `json:"includeDeclaration"`
}

type lspDocumentSymbolParams struct {
	TextDocument lspTextDocumentIdentifier `json:"textDocument"`
}

type lspWorkspaceSymbolParams struct {
	Query string `json:"query"`
}

type lspDiagnosticParams struct {
	TextDocument lspTextDocumentIdentifier `json:"textDocument"`
}
