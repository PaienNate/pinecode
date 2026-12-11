package mcp

import (
	"os"
	"path/filepath"
	"testing"
)

func TestImportExternalImportsDisabledAndRespectsExistingAndDeletes(t *testing.T) {
	userHome := t.TempDir()
	pineHome := filepath.Join(userHome, ".pinecode")

	writeFile := func(rel, content string) {
		t.Helper()
		full := filepath.Join(userHome, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// Pre-existing PineCode server should never be overwritten.
	writeFile(".pinecode/mcp.json", `{"mcpServers":{"own":{"command":"my-own","args":["--keep"]}}}`)
	// Claude config with both non-MCP top-level keys and mcpServers.
	writeFile(".claude.json", `{"numStartups":3,"mcpServers":{"own":{"command":"claude-override"},"claude-srv":{"command":"npx","args":["-y","@acme/claude"]}}}`)
	// Cursor config.
	writeFile(".cursor/mcp.json", `{"mcpServers":{"cursor-srv":{"url":"https://mcp.cursor.example/sse","headers":{"Authorization":"Bearer ${CURSOR_TOKEN}"}}}}`)
	// OpenCode config (nested mcp.servers + argv command + environment).
	writeFile(".config/opencode/opencode.json", `{"mcp":{"servers":{"oc-srv":{"type":"local","command":["node","server.js"],"environment":{"FOO":"bar"}}}}}`)
	// Codex TOML config.
	writeFile(".codex/config.toml", `
[mcp_servers.codex-srv]
command = "uvx"
args = ["fastctx"]

[mcp_servers.codex-srv.env]
TOKEN = "${CODEX_TOKEN}"
`)

	added, err := ImportExternal(pineHome, userHome)
	if err != nil {
		t.Fatalf("ImportExternal: %v", err)
	}
	if added != 4 {
		t.Fatalf("added = %d, want 4", added)
	}

	loaded := Load(LoadOptions{Home: pineHome, CWD: t.TempDir(), Trust: TrustAsk})
	byName := map[string]Declaration{}
	for _, d := range loaded.Declarations {
		byName[d.Name] = d
	}

	// Existing server keeps its original command and remains enabled.
	if own, ok := byName["own"]; !ok || own.Command != "my-own" || own.Disabled {
		t.Fatalf("own server mutated: %+v", own)
	}
	// All 4 imported servers must be disabled by default.
	for _, name := range []string{"claude-srv", "cursor-srv", "oc-srv", "codex-srv"} {
		decl, ok := byName[name]
		if !ok {
			t.Fatalf("missing imported server %q", name)
		}
		if !decl.Disabled {
			t.Fatalf("imported server %q must default to disabled=true", name)
		}
	}
	if got := byName["oc-srv"]; got.Command != "node" || len(got.Args) != 1 || got.Args[0] != "server.js" || got.Env["FOO"] != "bar" {
		t.Fatalf("unexpected oc-srv: %+v", got)
	}
	if got := byName["codex-srv"]; got.Command != "uvx" || len(got.Args) != 1 || got.Args[0] != "fastctx" {
		t.Fatalf("unexpected codex-srv: %+v", got)
	}
	// Raw file must preserve ${CURSOR_TOKEN} without expanding it on disk.
	detail, ok := Read(LoadOptions{Home: pineHome, CWD: t.TempDir()}, ScopeGlobal, "cursor-srv")
	if !ok || !detail.Disabled {
		t.Fatalf("Read(cursor-srv) = %+v, %v", detail, ok)
	}

	// Deleting an imported server must not cause it to be re-imported on next boot.
	if err := Delete(LoadOptions{Home: pineHome, CWD: t.TempDir()}, ScopeGlobal, "claude-srv"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	addedAgain, err := ImportExternal(pineHome, userHome)
	if err != nil {
		t.Fatalf("second ImportExternal: %v", err)
	}
	if addedAgain != 0 {
		t.Fatalf("re-imported deleted server: addedAgain=%d", addedAgain)
	}
	if _, ok := Read(LoadOptions{Home: pineHome, CWD: t.TempDir()}, ScopeGlobal, "claude-srv"); ok {
		t.Fatal("deleted server was resurrected on second import")
	}
}
