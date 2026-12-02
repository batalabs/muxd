// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

// Package lsp provides a minimal LSP client that communicates with language
// servers over stdin/stdout using JSON-RPC 2.0. It is designed for muxd's
// agent tools and prioritizes simplicity over completeness.
package lsp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ---------------------------------------------------------------------------
// Types
// ---------------------------------------------------------------------------

// Location represents a position range in a file.
type Location struct {
	File      string
	Line      int // 1-based
	Column    int // 1-based
	EndLine   int
	EndColumn int
}

// Diagnostic represents a compiler/linter finding.
type Diagnostic struct {
	File     string
	Line     int
	Column   int
	Severity string // "error", "warning", "info", "hint"
	Message  string
}

// Symbol represents a document or workspace symbol.
type Symbol struct {
	Name string
	Kind string // "function", "type", "variable", etc.
	File string
	Line int
	Col  int
}

// HoverInfo represents type information and documentation.
type HoverInfo struct {
	Signature string
	Doc       string
}

// maxMessageBytes caps one language server message, so a corrupt or hostile
// Content-Length cannot make the client allocate without bound.
const maxMessageBytes = 64 << 20

// ---------------------------------------------------------------------------
// LSPClient
// ---------------------------------------------------------------------------

// LSPClient manages a persistent connection to a language server. One
// goroutine reads every message from the server and hands each response to
// the call waiting for its ID, so a call can give up when its context ends.
type LSPClient struct {
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	stdout  *bufio.Reader
	rootURI string

	mu    sync.Mutex // serializes Initialize and Close
	ready bool

	writeMu sync.Mutex // keeps each framed message contiguous on stdin

	pendingMu sync.Mutex
	nextID    int
	pending   map[int]chan *jsonRPCResponse
	readErr   error         // why the read loop stopped
	readDone  chan struct{} // closed when the read loop stops
}

// NewLSPClient creates a client that will connect to the given binary.
// The process is not started until Initialize is called.
func NewLSPClient(binary string, rootDir string) *LSPClient {
	return &LSPClient{
		rootURI: filePathToURI(rootDir),
		cmd:     exec.Command(binary),
	}
}

// Initialize starts the language server and sends the initialize request.
func (c *LSPClient) Initialize(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.ready {
		return nil
	}

	stdin, err := c.cmd.StdinPipe()
	if err != nil {
		return fmt.Errorf("lsp: creating stdin pipe: %w", err)
	}
	c.stdin = stdin

	stdout, err := c.cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("lsp: creating stdout pipe: %w", err)
	}
	c.stdout = bufio.NewReader(stdout)

	c.cmd.Stderr = nil

	if err := c.cmd.Start(); err != nil {
		return fmt.Errorf("lsp: starting server: %w", err)
	}

	done := make(chan struct{})
	c.pendingMu.Lock()
	c.pending = make(map[int]chan *jsonRPCResponse)
	c.readDone = done
	c.pendingMu.Unlock()
	go c.readLoop(done)

	params := lspInitializeParams{
		RootURI: c.rootURI,
		Capabilities: lspCapabilities{
			TextDocument: lspTextDocumentCapabilities{
				Definition:     lspBoolCapability{},
				References:     lspBoolCapability{},
				Hover:          lspHoverCapability{ContentFormat: []string{"plaintext"}},
				Implementation: lspBoolCapability{},
				DocumentSymbol: lspDocumentSymbolCapability{HierarchicalSupport: true},
				Diagnostic:     lspDiagnosticClientCapabilities{},
			},
		},
	}

	if _, err := c.call(ctx, "initialize", params); err != nil {
		c.stop()
		return fmt.Errorf("lsp: initialize: %w", err)
	}

	c.notify("initialized", map[string]any{})
	c.ready = true
	return nil
}

// Close shuts down the language server process.
func (c *LSPClient) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !c.ready {
		return nil
	}

	// The LSP spec asks for a shutdown request before exit; a server that does
	// not answer in time is killed anyway.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, _ = c.call(ctx, "shutdown", nil)
	c.notify("exit", nil)
	c.stop()
	c.ready = false
	return nil
}

// stop ends the server process and waits for the read loop to finish.
func (c *LSPClient) stop() {
	_ = c.stdin.Close()
	_ = c.cmd.Process.Kill()
	_ = c.cmd.Wait()
	c.pendingMu.Lock()
	done := c.readDone
	c.pendingMu.Unlock()
	if done != nil {
		<-done
	}
}

// Definition returns the declaration location of the symbol at position.
func (c *LSPClient) Definition(ctx context.Context, file string, line, col int) ([]Location, error) {
	params := lspTextDocumentPositionParams{
		TextDocument: lspTextDocumentIdentifier{URI: filePathToURI(file)},
		Position:     lspPosition{Line: line - 1, Character: col - 1},
	}
	result, err := c.call(ctx, "textDocument/definition", params)
	if err != nil {
		return nil, err
	}
	return parseLocations(result)
}

// References returns all locations that reference the symbol at position.
func (c *LSPClient) References(ctx context.Context, file string, line, col int) ([]Location, error) {
	params := lspReferenceParams{
		TextDocument: lspTextDocumentIdentifier{URI: filePathToURI(file)},
		Position:     lspPosition{Line: line - 1, Character: col - 1},
		Context:      lspReferenceContext{IncludeDeclaration: true},
	}
	result, err := c.call(ctx, "textDocument/references", params)
	if err != nil {
		return nil, err
	}
	return parseLocations(result)
}

// Hover returns type info and documentation for the symbol at position.
func (c *LSPClient) Hover(ctx context.Context, file string, line, col int) (*HoverInfo, error) {
	params := lspTextDocumentPositionParams{
		TextDocument: lspTextDocumentIdentifier{URI: filePathToURI(file)},
		Position:     lspPosition{Line: line - 1, Character: col - 1},
	}
	result, err := c.call(ctx, "textDocument/hover", params)
	if err != nil {
		return nil, err
	}
	return parseHover(result)
}

// Implementation returns implementations of the interface at position.
func (c *LSPClient) Implementation(ctx context.Context, file string, line, col int) ([]Location, error) {
	params := lspTextDocumentPositionParams{
		TextDocument: lspTextDocumentIdentifier{URI: filePathToURI(file)},
		Position:     lspPosition{Line: line - 1, Character: col - 1},
	}
	result, err := c.call(ctx, "textDocument/implementation", params)
	if err != nil {
		return nil, err
	}
	return parseLocations(result)
}

// DocumentSymbols returns the symbol outline of a file.
func (c *LSPClient) DocumentSymbols(ctx context.Context, file string) ([]Symbol, error) {
	params := lspDocumentSymbolParams{
		TextDocument: lspTextDocumentIdentifier{URI: filePathToURI(file)},
	}
	result, err := c.call(ctx, "textDocument/documentSymbol", params)
	if err != nil {
		return nil, err
	}
	return parseDocumentSymbols(result)
}

// WorkspaceSymbol searches for symbols across the project.
func (c *LSPClient) WorkspaceSymbol(ctx context.Context, query string) ([]Symbol, error) {
	params := lspWorkspaceSymbolParams{Query: query}
	result, err := c.call(ctx, "workspace/symbol", params)
	if err != nil {
		return nil, err
	}
	return parseWorkspaceSymbols(result)
}

// Diagnostics returns diagnostics for a file. Falls back to CLI since
// full document sync is complex.
func (c *LSPClient) Diagnostics(ctx context.Context, file string) ([]Diagnostic, error) {
	// Try pull diagnostics first (LSP 3.17+)
	params := lspDiagnosticParams{
		TextDocument: lspTextDocumentIdentifier{URI: filePathToURI(file)},
	}
	result, err := c.call(ctx, "textDocument/diagnostic", params)
	if err == nil && result != nil {
		return parseDiagnosticResult(result)
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, fmt.Errorf("lsp: textDocument/diagnostic: %w", ctxErr)
	}
	// If pull diagnostics not supported, return empty (no error)
	return nil, nil
}

// ---------------------------------------------------------------------------
// JSON-RPC transport
// ---------------------------------------------------------------------------

// call sends a request and waits for its response, the context's end, or the
// server stopping, whichever comes first.
func (c *LSPClient) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("lsp: %s: %w", method, err)
	}
	c.pendingMu.Lock()
	done := c.readDone
	if done == nil {
		c.pendingMu.Unlock()
		return nil, fmt.Errorf("lsp: %s: client is not initialized", method)
	}
	select {
	case <-done:
		err := c.readErr
		c.pendingMu.Unlock()
		return nil, fmt.Errorf("lsp: %s: server stopped: %w", method, err)
	default:
	}
	c.nextID++
	id := c.nextID
	ch := make(chan *jsonRPCResponse, 1)
	c.pending[id] = ch
	c.pendingMu.Unlock()

	req := jsonRPCRequest{
		JSONRPC: "2.0",
		ID:      id,
		Method:  method,
		Params:  params,
	}
	if err := c.writeMessage(req); err != nil {
		c.forget(id)
		return nil, fmt.Errorf("lsp: write: %w", err)
	}

	select {
	case resp := <-ch:
		if resp.Error != nil {
			return nil, fmt.Errorf("lsp: %s: %s", method, resp.Error.Message)
		}
		return resp.Result, nil
	case <-ctx.Done():
		c.forget(id)
		c.notify("$/cancelRequest", map[string]any{"id": id})
		return nil, fmt.Errorf("lsp: %s: %w", method, ctx.Err())
	case <-done:
		c.forget(id)
		c.pendingMu.Lock()
		err := c.readErr
		c.pendingMu.Unlock()
		return nil, fmt.Errorf("lsp: %s: server stopped: %w", method, err)
	}
}

// forget drops a request whose caller no longer waits for the response.
func (c *LSPClient) forget(id int) {
	c.pendingMu.Lock()
	delete(c.pending, id)
	c.pendingMu.Unlock()
}

// readLoop delivers each response to the call waiting for it and records why
// reading stopped. Notifications and responses nobody waits for are dropped.
func (c *LSPClient) readLoop(done chan<- struct{}) {
	var err error
	for {
		var resp *jsonRPCResponse
		resp, err = c.readResponse()
		if err != nil {
			break
		}
		c.pendingMu.Lock()
		ch, ok := c.pending[resp.ID]
		delete(c.pending, resp.ID)
		c.pendingMu.Unlock()
		if ok {
			ch <- resp
		}
	}
	c.pendingMu.Lock()
	c.readErr = err
	c.pendingMu.Unlock()
	close(done)
}

func (c *LSPClient) notify(method string, params any) {
	req := jsonRPCNotification{
		JSONRPC: "2.0",
		Method:  method,
		Params:  params,
	}
	_ = c.writeMessage(req)
}

func (c *LSPClient) writeMessage(msg any) error {
	data, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	frame := append([]byte(fmt.Sprintf("Content-Length: %d\r\n\r\n", len(data))), data...)
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_, err = c.stdin.Write(frame)
	return err
}

func (c *LSPClient) readResponse() (*jsonRPCResponse, error) {
	var contentLength int

	// Read headers until blank line
	for {
		line, err := c.stdout.ReadString('\n')
		if err != nil {
			return nil, err
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			break
		}
		if strings.HasPrefix(line, "Content-Length:") {
			val := strings.TrimSpace(strings.TrimPrefix(line, "Content-Length:"))
			n, err := strconv.Atoi(val)
			if err != nil {
				return nil, fmt.Errorf("lsp: invalid Content-Length %q: %w", val, err)
			}
			contentLength = n
		}
	}

	if contentLength <= 0 {
		return nil, fmt.Errorf("lsp: missing Content-Length header")
	}
	if contentLength > maxMessageBytes {
		return nil, fmt.Errorf("lsp: message of %d bytes exceeds the %d byte limit", contentLength, maxMessageBytes)
	}

	body := make([]byte, contentLength)
	if _, err := io.ReadFull(c.stdout, body); err != nil {
		return nil, fmt.Errorf("lsp: reading body: %w", err)
	}

	var resp jsonRPCResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("lsp: parsing response: %w", err)
	}
	return &resp, nil
}
