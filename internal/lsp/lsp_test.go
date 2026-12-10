package lsp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestHelperLSPServer acts as a minimal stdio JSON-RPC LSP server when the test
// binary is re-executed with PINECODE_FAKE_LSP=1.
func TestHelperLSPServer(t *testing.T) {
	if os.Getenv("PINECODE_FAKE_LSP") != "1" {
		return
	}
	runFakeLSPServer(os.Stdin, os.Stdout)
	os.Exit(0)
}

func runFakeLSPServer(r io.Reader, w io.Writer) {
	br := bufio.NewReader(r)
	write := func(v any) {
		body, _ := json.Marshal(v)
		_, _ = fmt.Fprintf(w, "Content-Length: %d\r\n\r\n%s", len(body), body)
	}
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
				n, _ := strconv.Atoi(strings.TrimSpace(trimmed[len("content-length:"):]))
				contentLen = n
			}
		}
		if contentLen <= 0 {
			continue
		}
		body := make([]byte, contentLen)
		if _, err := io.ReadFull(br, body); err != nil {
			return
		}
		var msg struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if json.Unmarshal(body, &msg) != nil {
			continue
		}
		var id any
		if len(msg.ID) > 0 {
			_ = json.Unmarshal(msg.ID, &id)
		}
		switch msg.Method {
		case "initialize":
			write(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"capabilities": map[string]any{}}})
		case "shutdown":
			write(map[string]any{"jsonrpc": "2.0", "id": id, "result": nil})
		case "exit":
			return
		case "textDocument/didOpen", "textDocument/didChange":
			var p struct {
				TextDocument struct {
					URI string `json:"uri"`
				} `json:"textDocument"`
			}
			_ = json.Unmarshal(msg.Params, &p)
			write(map[string]any{
				"jsonrpc": "2.0",
				"method":  "textDocument/publishDiagnostics",
				"params": map[string]any{
					"uri": p.TextDocument.URI,
					"diagnostics": []Diagnostic{{
						Range:    Range{Start: Position{Line: 1, Character: 4}, End: Position{Line: 1, Character: 8}},
						Severity: 1,
						Source:   "fake-lsp",
						Message:  "unused symbol foo",
					}},
				},
			})
		case "textDocument/diagnostic":
			write(map[string]any{
				"jsonrpc": "2.0",
				"id":      id,
				"error":   map[string]any{"code": -32601, "message": "method not found"},
			})
		case "textDocument/definition":
			var p struct {
				TextDocument struct {
					URI string `json:"uri"`
				} `json:"textDocument"`
			}
			_ = json.Unmarshal(msg.Params, &p)
			write(map[string]any{
				"jsonrpc": "2.0",
				"id":      id,
				"result": []map[string]any{{
					"targetUri":            p.TextDocument.URI,
					"targetSelectionRange": Range{Start: Position{Line: 0, Character: 5}, End: Position{Line: 0, Character: 8}},
				}},
			})
		case "textDocument/references":
			var p struct {
				TextDocument struct {
					URI string `json:"uri"`
				} `json:"textDocument"`
			}
			_ = json.Unmarshal(msg.Params, &p)
			write(map[string]any{
				"jsonrpc": "2.0",
				"id":      id,
				"result": []Location{
					{URI: p.TextDocument.URI, Range: Range{Start: Position{Line: 0, Character: 5}, End: Position{Line: 0, Character: 8}}},
					{URI: p.TextDocument.URI, Range: Range{Start: Position{Line: 2, Character: 1}, End: Position{Line: 2, Character: 4}}},
				},
			})
		case "textDocument/rename":
			var p struct {
				TextDocument struct {
					URI string `json:"uri"`
				} `json:"textDocument"`
				NewName string `json:"newName"`
			}
			_ = json.Unmarshal(msg.Params, &p)
			if p.NewName == "ESCAPE" {
				write(map[string]any{
					"jsonrpc": "2.0",
					"id":      id,
					"result": WorkspaceEdit{
						Changes: map[string][]TextEdit{
							pathToURI("/etc/passwd"): {{Range: Range{}, NewText: "hacked"}},
						},
					},
				})
				continue
			}
			write(map[string]any{
				"jsonrpc": "2.0",
				"id":      id,
				"result": WorkspaceEdit{
					Changes: map[string][]TextEdit{
						p.TextDocument.URI: {
							{Range: Range{Start: Position{Line: 0, Character: 5}, End: Position{Line: 0, Character: 8}}, NewText: p.NewName},
							{Range: Range{Start: Position{Line: 1, Character: 1}, End: Position{Line: 1, Character: 4}}, NewText: p.NewName},
						},
					},
				},
			})
		}
	}
}

func TestLSPClientEndToEnd(t *testing.T) {
	t.Setenv("PINECODE_FAKE_LSP", "1")
	dir := t.TempDir()
	sample := filepath.Join(dir, "main.go")
	if err := os.WriteFile(sample, []byte("func foo() {}\n\tfoo()\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	pool := NewPool([]ServerSpec{{
		ID:         "fake",
		Command:    os.Args[0],
		Args:       []string{"-test.run=^TestHelperLSPServer$"},
		Extensions: map[string]string{".go": "go"},
	}})
	defer pool.StopAll()

	ctx := context.Background()
	client, langID, err := pool.ClientFor(ctx, dir, sample)
	if err != nil {
		t.Fatalf("ClientFor: %v", err)
	}
	if langID != "go" {
		t.Fatalf("langID = %q, want go", langID)
	}

	// GotoDefinition (LocationLink response)
	defs, err := client.GotoDefinition(ctx, sample, langID, 1, 2)
	if err != nil || len(defs) != 1 || defs[0].Range.Start.Line != 0 {
		t.Fatalf("GotoDefinition = %+v, err=%v", defs, err)
	}

	// FindReferences
	refs, err := client.FindReferences(ctx, sample, langID, 0, 5, true)
	if err != nil || len(refs) != 2 {
		t.Fatalf("FindReferences = %+v, err=%v", refs, err)
	}

	// Diagnostics (via publishDiagnostics push fallback)
	diags, err := client.Diagnostics(ctx, sample, langID)
	if err != nil || len(diags) != 1 || diags[0].SeverityLabel() != "error" {
		t.Fatalf("Diagnostics = %+v, err=%v", diags, err)
	}

	// Rename inside workspace
	res, err := client.Rename(ctx, sample, langID, 0, 5, "bar")
	if err != nil || res.TotalEdits != 2 || len(res.Files) != 1 {
		t.Fatalf("Rename = %+v, err=%v", res, err)
	}
	gotBytes, err := os.ReadFile(sample)
	if err != nil {
		t.Fatal(err)
	}
	if string(gotBytes) != "func bar() {}\n\tbar()\n" {
		t.Fatalf("renamed file = %q, want %q", string(gotBytes), "func bar() {}\n\tbar()\n")
	}

	// Rename escaping workspace must be refused
	if _, err := client.Rename(ctx, sample, langID, 0, 5, "ESCAPE"); err == nil {
		t.Fatal("expected workspace-escape rename to be rejected")
	}
}
