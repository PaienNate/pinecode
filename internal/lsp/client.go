// Package lsp provides a pooled, multi-language Language Server Protocol (LSP)
// client over stdio JSON-RPC 2.0 (Content-Length framing) for PineCode's
// semantic code navigation, diagnostics, and refactoring tools.
package lsp

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf16"

	"auth/internal/platform"
)

// Position is a 0-based line and UTF-16 character offset inside a document.
type Position struct {
	Line      int `json:"line"`
	Character int `json:"character"`
}

// Range spans from Start (inclusive) to End (exclusive).
type Range struct {
	Start Position `json:"start"`
	End   Position `json:"end"`
}

// Location names a range inside a document URI (and its decoded file path).
type Location struct {
	URI   string `json:"uri"`
	Path  string `json:"path,omitempty"`
	Range Range  `json:"range"`
}

// Diagnostic is a compiler or linter message reported by the language server.
type Diagnostic struct {
	Range    Range  `json:"range"`
	Severity int    `json:"severity,omitempty"` // 1=Error, 2=Warning, 3=Info, 4=Hint
	Code     any    `json:"code,omitempty"`
	Source   string `json:"source,omitempty"`
	Message  string `json:"message"`
}

// SeverityLabel returns a human-readable severity string.
func (d Diagnostic) SeverityLabel() string {
	switch d.Severity {
	case 1:
		return "error"
	case 2:
		return "warning"
	case 3:
		return "info"
	case 4:
		return "hint"
	default:
		return "diagnostic"
	}
}

// TextEdit replaces Range with NewText.
type TextEdit struct {
	Range   Range  `json:"range"`
	NewText string `json:"newText"`
}

// WorkspaceEdit is the result of textDocument/rename.
type WorkspaceEdit struct {
	Changes         map[string][]TextEdit `json:"changes,omitempty"`
	DocumentChanges []json.RawMessage     `json:"documentChanges,omitempty"`
}

// FileEditSummary records how many edits were applied to one file.
type FileEditSummary struct {
	Path  string `json:"path"`
	Edits int    `json:"edits"`
}

// RenameResult summarizes a workspace-wide rename applied to disk.
type RenameResult struct {
	Files      []FileEditSummary `json:"files"`
	TotalEdits int               `json:"totalEdits"`
}

type rpcRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      int64  `json:"id"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type rpcNotification struct {
	JSONRPC string `json:"jsonrpc"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *rpcError) Error() string {
	return fmt.Sprintf("LSP RPC error %d: %s", e.Code, e.Message)
}

type rpcResponse struct {
	Result json.RawMessage
	Err    *rpcError
}

type openDocState struct {
	version int
	hash    [32]byte
	langID  string
}

// Client manages a single running LSP server process for one workspace root.
type Client struct {
	workspaceRoot string
	command       string
	args          []string

	cmd      *exec.Cmd
	stdin    io.WriteCloser
	writeMu  sync.Mutex
	closeJob func()

	nextID atomic.Int64

	mu         sync.Mutex
	pending    map[int64]chan rpcResponse
	docs       map[string]*openDocState
	diags      map[string][]Diagnostic
	diagWaiter map[string][]chan struct{}
	closed     bool
	done       chan struct{}
	closeOnce  sync.Once
}

const (
	lspInitTimeout = 20 * time.Second
	lspCallTimeout = 20 * time.Second
	lspDiagWait    = 1500 * time.Millisecond
)

// StartClient launches an LSP server subprocess and completes the initialize handshake.
func StartClient(ctx context.Context, workspaceRoot, command string, args []string) (*Client, error) {
	absRoot, err := filepath.Abs(workspaceRoot)
	if err != nil {
		return nil, fmt.Errorf("resolve workspace root: %w", err)
	}
	cmd := exec.Command(command, args...)
	cmd.Dir = absRoot
	platform.DetachProcessGroup(cmd)
	platform.AdaptCommand(cmd)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("lsp stdin pipe: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("lsp stdout pipe: %w", err)
	}
	cmd.Stderr = io.Discard
	cmd.WaitDelay = 2 * time.Second

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start lsp server %s: %w", command, err)
	}
	closeJob, _ := platform.KillTreeOnClose(cmd)

	c := &Client{
		workspaceRoot: absRoot,
		command:       command,
		args:          append([]string(nil), args...),
		cmd:           cmd,
		stdin:         stdin,
		closeJob:      closeJob,
		pending:       map[int64]chan rpcResponse{},
		docs:          map[string]*openDocState{},
		diags:         map[string][]Diagnostic{},
		diagWaiter:    map[string][]chan struct{}{},
		done:          make(chan struct{}),
	}

	go c.readLoop(stdout)
	go func() {
		_ = cmd.Wait()
		c.markClosed()
	}()

	initCtx, cancel := context.WithTimeout(ctx, lspInitTimeout)
	defer cancel()
	initParams := map[string]any{
		"processId": os.Getpid(),
		"rootUri":   pathToURI(absRoot),
		"rootPath":  absRoot,
		"capabilities": map[string]any{
			"textDocument": map[string]any{
				"definition": map[string]any{"linkSupport": true},
				"references": map[string]any{},
				"rename":     map[string]any{"prepareSupport": false},
				"publishDiagnostics": map[string]any{
					"relatedInformation": false,
				},
				"synchronization": map[string]any{
					"didSave": true,
				},
			},
			"workspace": map[string]any{
				"workspaceEdit": map[string]any{
					"documentChanges": true,
				},
			},
		},
		"workspaceFolders": []map[string]any{
			{"uri": pathToURI(absRoot), "name": filepath.Base(absRoot)},
		},
	}
	if err := c.call(initCtx, "initialize", initParams, nil); err != nil {
		_ = c.Close()
		return nil, fmt.Errorf("lsp initialize (%s): %w", command, err)
	}
	if err := c.notify("initialized", map[string]any{}); err != nil {
		_ = c.Close()
		return nil, fmt.Errorf("lsp initialized (%s): %w", command, err)
	}
	return c, nil
}

// Alive reports whether the LSP process is still running.
func (c *Client) Alive() bool {
	select {
	case <-c.done:
		return false
	default:
		return true
	}
}

// Close shuts down the LSP server and terminates its process tree.
func (c *Client) Close() error {
	c.closeOnce.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = c.call(ctx, "shutdown", nil, nil)
		_ = c.notify("exit", nil)
		_ = c.stdin.Close()

		select {
		case <-c.done:
		case <-time.After(1500 * time.Millisecond):
			_ = platform.TerminateProcessGroup(c.cmd, time.Second)
		}
		if c.closeJob != nil {
			c.closeJob()
		}
		c.markClosed()
	})
	return nil
}

func (c *Client) markClosed() {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	for id, ch := range c.pending {
		close(ch)
		delete(c.pending, id)
	}
	for uri, waiters := range c.diagWaiter {
		for _, w := range waiters {
			close(w)
		}
		delete(c.diagWaiter, uri)
	}
	close(c.done)
	c.mu.Unlock()
}

func (c *Client) writeMessage(payload any) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	header := fmt.Sprintf("Content-Length: %d\r\n\r\n", len(body))
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if _, err := io.WriteString(c.stdin, header); err != nil {
		return err
	}
	_, err = c.stdin.Write(body)
	return err
}

func (c *Client) notify(method string, params any) error {
	if !c.Alive() {
		return errors.New("lsp server is closed")
	}
	return c.writeMessage(rpcNotification{
		JSONRPC: "2.0",
		Method:  method,
		Params:  params,
	})
}

func (c *Client) call(ctx context.Context, method string, params any, out any) error {
	if !c.Alive() {
		return errors.New("lsp server is closed")
	}
	id := c.nextID.Add(1)
	ch := make(chan rpcResponse, 1)

	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return errors.New("lsp server is closed")
	}
	c.pending[id] = ch
	c.mu.Unlock()

	if err := c.writeMessage(rpcRequest{
		JSONRPC: "2.0",
		ID:      id,
		Method:  method,
		Params:  params,
	}); err != nil {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return err
	}

	select {
	case resp, ok := <-ch:
		if !ok {
			return fmt.Errorf("lsp server exited during %s", method)
		}
		if resp.Err != nil {
			return resp.Err
		}
		if out != nil && len(resp.Result) > 0 && string(bytes.TrimSpace(resp.Result)) != "null" {
			if err := json.Unmarshal(resp.Result, out); err != nil {
				return fmt.Errorf("decode %s result: %w", method, err)
			}
		}
		return nil
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return ctx.Err()
	}
}

func (c *Client) readLoop(r io.Reader) {
	defer c.markClosed()
	br := bufio.NewReaderSize(r, 64*1024)
	for {
		contentLen := -1
		for {
			line, err := br.ReadString('\n')
			if err != nil {
				return
			}
			trimmed := strings.TrimSpace(line)
			if trimmed == "" {
				break
			}
			if strings.HasPrefix(strings.ToLower(trimmed), "content-length:") {
				rawLen := strings.TrimSpace(trimmed[len("content-length:"):])
				if n, convErr := strconv.Atoi(rawLen); convErr == nil {
					contentLen = n
				}
			}
		}
		if contentLen <= 0 {
			continue
		}
		if contentLen > 32<<20 {
			// Discard the oversized body bytes so Content-Length framing stays
			// synchronized instead of reading body bytes as future headers.
			if _, err := io.CopyN(io.Discard, br, int64(contentLen)); err != nil {
				return
			}
			continue
		}
		body := make([]byte, contentLen)
		if _, err := io.ReadFull(br, body); err != nil {
			return
		}
		c.dispatch(body)
	}
}

func (c *Client) dispatch(body []byte) {
	var env struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
		Result json.RawMessage `json:"result"`
		Error  *rpcError       `json:"error"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		return
	}

	hasID := len(env.ID) > 0 && string(bytes.TrimSpace(env.ID)) != "null"

	// Server-to-client request: reply asynchronously with null result so
	// readLoop never deadlocks if the server's stdin pipe buffer is full while
	// it blocks writing to stdout.
	if env.Method != "" && hasID {
		var rawID any
		_ = json.Unmarshal(env.ID, &rawID)
		go func() {
			_ = c.writeMessage(map[string]any{
				"jsonrpc": "2.0",
				"id":      rawID,
				"result":  nil,
			})
		}()
		return
	}

	// Response to one of our requests.
	if env.Method == "" && hasID {
		var id int64
		if err := json.Unmarshal(env.ID, &id); err != nil {
			return
		}
		c.mu.Lock()
		ch, ok := c.pending[id]
		if ok {
			delete(c.pending, id)
		}
		c.mu.Unlock()
		if ok {
			ch <- rpcResponse{Result: env.Result, Err: env.Error}
		}
		return
	}

	// Server notification.
	if env.Method == "textDocument/publishDiagnostics" {
		var p struct {
			URI         string       `json:"uri"`
			Diagnostics []Diagnostic `json:"diagnostics"`
		}
		if json.Unmarshal(env.Params, &p) == nil && p.URI != "" {
			key := normalizeURI(p.URI)
			c.mu.Lock()
			c.diags[key] = p.Diagnostics
			waiters := c.diagWaiter[key]
			delete(c.diagWaiter, key)
			c.mu.Unlock()
			for _, w := range waiters {
				close(w)
			}
		}
	}
}

// syncDocument ensures filePath is open and up to date with its current disk bytes.
func (c *Client) syncDocument(filePath, langID string) (string, bool, error) {
	absPath, err := filepath.Abs(filePath)
	if err != nil {
		return "", false, err
	}
	data, err := os.ReadFile(absPath)
	if err != nil {
		return "", false, err
	}
	sum := sha256.Sum256(data)
	uri := pathToURI(absPath)
	key := normalizeURI(uri)

	c.mu.Lock()
	state := c.docs[key]
	if state == nil {
		state = &openDocState{version: 1, hash: sum, langID: langID}
		c.docs[key] = state
		c.mu.Unlock()
		err = c.notify("textDocument/didOpen", map[string]any{
			"textDocument": map[string]any{
				"uri":        uri,
				"languageId": langID,
				"version":    1,
				"text":       string(data),
			},
		})
		return uri, true, err
	}
	if state.hash == sum {
		c.mu.Unlock()
		return uri, false, nil
	}
	state.version++
	state.hash = sum
	ver := state.version
	c.mu.Unlock()

	err = c.notify("textDocument/didChange", map[string]any{
		"textDocument": map[string]any{
			"uri":     uri,
			"version": ver,
		},
		"contentChanges": []map[string]any{
			{"text": string(data)},
		},
	})
	return uri, true, err
}

// GotoDefinition resolves symbol definition locations at 0-based (line, col).
func (c *Client) GotoDefinition(ctx context.Context, filePath, langID string, line, col int) ([]Location, error) {
	uri, _, err := c.syncDocument(filePath, langID)
	if err != nil {
		return nil, err
	}
	callCtx, cancel := context.WithTimeout(ctx, lspCallTimeout)
	defer cancel()

	var raw json.RawMessage
	if err := c.call(callCtx, "textDocument/definition", map[string]any{
		"textDocument": map[string]any{"uri": uri},
		"position":     Position{Line: line, Character: col},
	}, &raw); err != nil {
		return nil, err
	}
	return decodeLocations(raw), nil
}

// FindReferences returns all reference locations for the symbol at 0-based (line, col).
func (c *Client) FindReferences(ctx context.Context, filePath, langID string, line, col int, includeDecl bool) ([]Location, error) {
	uri, _, err := c.syncDocument(filePath, langID)
	if err != nil {
		return nil, err
	}
	callCtx, cancel := context.WithTimeout(ctx, lspCallTimeout)
	defer cancel()

	var raw json.RawMessage
	if err := c.call(callCtx, "textDocument/references", map[string]any{
		"textDocument": map[string]any{"uri": uri},
		"position":     Position{Line: line, Character: col},
		"context":      map[string]any{"includeDeclaration": includeDecl},
	}, &raw); err != nil {
		return nil, err
	}
	return decodeLocations(raw), nil
}

// Diagnostics returns diagnostics for filePath, trying pull diagnostics first
// and falling back to waiting for publishDiagnostics notifications.
func (c *Client) Diagnostics(ctx context.Context, filePath, langID string) ([]Diagnostic, error) {
	absPath, err := filepath.Abs(filePath)
	if err != nil {
		return nil, err
	}
	uri := pathToURI(absPath)
	key := normalizeURI(uri)

	// Register waiter before didOpen/didChange so we never miss a fast push.
	waiter := make(chan struct{})
	c.mu.Lock()
	c.diagWaiter[key] = append(c.diagWaiter[key], waiter)
	c.mu.Unlock()

	_, changed, err := c.syncDocument(absPath, langID)
	if err != nil {
		return nil, err
	}

	// Try LSP 3.17 pull diagnostics first; ignore MethodNotFound and fall back to push.
	pullCtx, cancelPull := context.WithTimeout(ctx, 3*time.Second)
	var pullRes struct {
		Items []Diagnostic `json:"items"`
	}
	pullErr := c.call(pullCtx, "textDocument/diagnostic", map[string]any{
		"textDocument": map[string]any{"uri": uri},
	}, &pullRes)
	cancelPull()
	if pullErr == nil && pullRes.Items != nil {
		return pullRes.Items, nil
	}

	// If file changed or we have no cached diagnostics yet, wait briefly for publishDiagnostics.
	c.mu.Lock()
	_, haveCached := c.diags[key]
	c.mu.Unlock()
	if changed || !haveCached {
		timer := time.NewTimer(lspDiagWait)
		select {
		case <-waiter:
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		}
		timer.Stop()
	}

	c.mu.Lock()
	diags := append([]Diagnostic(nil), c.diags[key]...)
	c.mu.Unlock()
	return diags, nil
}

// Rename renames the symbol at 0-based (line, col) across the workspace and
// applies the resulting edits to disk (refusing any edit outside workspaceRoot).
func (c *Client) Rename(ctx context.Context, filePath, langID string, line, col int, newName string) (RenameResult, error) {
	uri, _, err := c.syncDocument(filePath, langID)
	if err != nil {
		return RenameResult{}, err
	}
	callCtx, cancel := context.WithTimeout(ctx, lspCallTimeout)
	defer cancel()

	var edit WorkspaceEdit
	if err := c.call(callCtx, "textDocument/rename", map[string]any{
		"textDocument": map[string]any{"uri": uri},
		"position":     Position{Line: line, Character: col},
		"newName":      newName,
	}, &edit); err != nil {
		return RenameResult{}, err
	}

	editsByFile, err := collectWorkspaceEdits(edit, c.workspaceRoot)
	if err != nil {
		return RenameResult{}, err
	}
	if len(editsByFile) == 0 {
		return RenameResult{}, nil
	}

	paths := make([]string, 0, len(editsByFile))
	for p := range editsByFile {
		paths = append(paths, p)
	}
	sort.Strings(paths)

	var res RenameResult
	for _, p := range paths {
		edits := editsByFile[p]
		if err := applyTextEditsToFile(p, edits); err != nil {
			return res, fmt.Errorf("apply rename to %s: %w", p, err)
		}
		// Keep the LSP server synchronized with the updated file on disk.
		if lID := LanguageIDForPath(p); lID != "" {
			_, _, _ = c.syncDocument(p, lID)
		}
		res.Files = append(res.Files, FileEditSummary{Path: p, Edits: len(edits)})
		res.TotalEdits += len(edits)
	}
	return res, nil
}

func collectWorkspaceEdits(edit WorkspaceEdit, workspaceRoot string) (map[string][]TextEdit, error) {
	absRoot, err := filepath.Abs(workspaceRoot)
	if err != nil {
		return nil, err
	}
	out := map[string][]TextEdit{}

	add := func(uri string, edits []TextEdit) error {
		if len(edits) == 0 {
			return nil
		}
		p, err := uriToPath(uri)
		if err != nil {
			return err
		}
		absPath, err := filepath.Abs(p)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(absRoot, absPath)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return fmt.Errorf("refusing LSP edit outside workspace: %s", absPath)
		}
		out[absPath] = append(out[absPath], edits...)
		return nil
	}

	for uri, edits := range edit.Changes {
		if err := add(uri, edits); err != nil {
			return nil, err
		}
	}
	for _, raw := range edit.DocumentChanges {
		var docEdit struct {
			TextDocument struct {
				URI string `json:"uri"`
			} `json:"textDocument"`
			Edits []TextEdit `json:"edits"`
		}
		if err := json.Unmarshal(raw, &docEdit); err == nil && docEdit.TextDocument.URI != "" {
			if err := add(docEdit.TextDocument.URI, docEdit.Edits); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

// applyTextEditsToFile applies LSP TextEdits (UTF-16 positions) in reverse order.
func applyTextEditsToFile(path string, edits []TextEdit) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	content := string(raw)

	// Precompute byte offsets of each line start.
	lineStarts := []int{0}
	for i := range len(content) {
		if content[i] == '\n' {
			lineStarts = append(lineStarts, i+1)
		}
	}

	offsetOf := func(pos Position) int {
		if pos.Line < 0 {
			return 0
		}
		if pos.Line >= len(lineStarts) {
			return len(content)
		}
		start := lineStarts[pos.Line]
		end := len(content)
		if pos.Line+1 < len(lineStarts) {
			end = lineStarts[pos.Line+1]
		}
		lineText := content[start:end]
		return start + utf16ColToByteOffset(lineText, pos.Character)
	}

	type byteEdit struct {
		start int
		end   int
		text  string
	}
	resolved := make([]byteEdit, 0, len(edits))
	for _, e := range edits {
		s := offsetOf(e.Range.Start)
		end := offsetOf(e.Range.End)
		if end < s {
			end = s
		}
		resolved = append(resolved, byteEdit{start: s, end: end, text: e.NewText})
	}

	// Sort descending by start offset (tie-break by end offset) so earlier indices stay valid.
	sort.Slice(resolved, func(i, j int) bool {
		if resolved[i].start != resolved[j].start {
			return resolved[i].start > resolved[j].start
		}
		return resolved[i].end > resolved[j].end
	})

	buf := []byte(content)
	for _, e := range resolved {
		if e.start < 0 || e.end > len(buf) || e.start > e.end {
			continue
		}
		next := make([]byte, 0, len(buf)-(e.end-e.start)+len(e.text))
		next = append(next, buf[:e.start]...)
		next = append(next, e.text...)
		next = append(next, buf[e.end:]...)
		buf = next
	}

	return os.WriteFile(path, buf, info.Mode().Perm()) //nolint:gosec // path is validated inside workspaceRoot by collectWorkspaceEdits
}

func utf16ColToByteOffset(line string, col int) int {
	if col <= 0 {
		return 0
	}
	units := 0
	for i, r := range line {
		if units >= col {
			return i
		}
		units += utf16.RuneLen(r)
	}
	return len(line)
}

func decodeLocations(raw json.RawMessage) []Location {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return nil
	}
	var out []Location
	add := func(uri string, r Range) {
		if uri == "" {
			return
		}
		p, _ := uriToPath(uri)
		out = append(out, Location{URI: uri, Path: p, Range: r})
	}
	if trimmed[0] == '{' {
		var single Location
		if json.Unmarshal(trimmed, &single) == nil && single.URI != "" {
			add(single.URI, single.Range)
		}
		return out
	}
	var items []json.RawMessage
	if json.Unmarshal(trimmed, &items) != nil {
		return nil
	}
	for _, item := range items {
		var loc Location
		if json.Unmarshal(item, &loc) == nil && loc.URI != "" {
			add(loc.URI, loc.Range)
			continue
		}
		var link struct {
			TargetURI            string `json:"targetUri"`
			TargetSelectionRange Range  `json:"targetSelectionRange"`
			TargetRange          Range  `json:"targetRange"`
		}
		if json.Unmarshal(item, &link) == nil && link.TargetURI != "" {
			r := link.TargetSelectionRange
			if r == (Range{}) {
				r = link.TargetRange
			}
			add(link.TargetURI, r)
		}
	}
	return out
}

func pathToURI(absPath string) string {
	slashed := filepath.ToSlash(absPath)
	if runtime.GOOS == "windows" && !strings.HasPrefix(slashed, "/") {
		slashed = "/" + slashed
	}
	u := &url.URL{Scheme: "file", Path: slashed}
	return u.String()
}

func uriToPath(rawURI string) (string, error) {
	u, err := url.Parse(rawURI)
	if err != nil {
		return "", err
	}
	if u.Scheme != "file" {
		return "", fmt.Errorf("unsupported URI scheme: %s", u.Scheme)
	}
	p := u.Path
	if runtime.GOOS == "windows" && len(p) >= 3 && p[0] == '/' && p[2] == ':' {
		p = p[1:]
	}
	return filepath.FromSlash(p), nil
}

func normalizeURI(rawURI string) string {
	if p, err := uriToPath(rawURI); err == nil {
		if abs, err := filepath.Abs(p); err == nil {
			return pathToURI(abs)
		}
	}
	return rawURI
}
