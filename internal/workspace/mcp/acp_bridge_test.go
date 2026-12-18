package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestPoolACPServersAndBridge(t *testing.T) {
	home := t.TempDir()
	dir := t.TempDir()

	globalCfg := `{
		"mcpServers": {
			"stdio-srv": {"command": "/bin/sh", "args": ["-c", "echo hi"], "env": {"FOO": "bar"}},
			"http-srv": {"type": "http", "url": "https://example.com/mcp", "headers": {"X-Key": "secret"}},
			"disabled-srv": {"type": "http", "url": "https://disabled.example.com/mcp", "disabled": true}
		}
	}`
	if err := os.WriteFile(filepath.Join(home, "mcp.json"), []byte(globalCfg), 0o600); err != nil {
		t.Fatalf("write global mcp.json: %v", err)
	}
	// Untrusted project server must not be forwarded.
	projDir := filepath.Join(dir, ".pinecode")
	if err := os.MkdirAll(projDir, 0o755); err != nil {
		t.Fatalf("mkdir .pinecode: %v", err)
	}
	projCfg := `{"mcpServers": {"untrusted-proj": {"command": "/bin/sh", "args": ["-c", "bad"]}}}`
	if err := os.WriteFile(filepath.Join(projDir, "mcp.json"), []byte(projCfg), 0o600); err != nil {
		t.Fatalf("write project mcp.json: %v", err)
	}

	pool := NewPool(nil, home, TrustAsk, 0, nil)
	specs := pool.ACPServers(dir)
	if len(specs) != 2 {
		t.Fatalf("expected 2 trusted enabled ACP MCP specs, got %d: %+v", len(specs), specs)
	}
	byName := map[string]ACPServerSpec{}
	for _, s := range specs {
		byName[s.Name] = s
	}
	if byName["stdio-srv"].Transport != "stdio" || byName["stdio-srv"].Command != "/bin/sh" || byName["stdio-srv"].Env["FOO"] != "bar" {
		t.Fatalf("unexpected stdio spec: %+v", byName["stdio-srv"])
	}
	if byName["http-srv"].Transport != "http" || byName["http-srv"].URL != "https://example.com/mcp" {
		t.Fatalf("unexpected http spec: %+v", byName["http-srv"])
	}

	// Test ACPBridge basic MCP handshake + tools/list + disconnect
	bridge := pool.NewACPBridge(dir)
	connID, err := bridge.Connect(t.Context(), "pinecode")
	if err != nil || connID == "" {
		t.Fatalf("bridge Connect failed: connID=%q err=%v", connID, err)
	}
	initRes, err := bridge.Message(t.Context(), connID, "initialize", nil)
	if err != nil {
		t.Fatalf("bridge initialize failed: %v", err)
	}
	initJSON, _ := json.Marshal(initRes)
	if string(initJSON) == "" {
		t.Fatal("empty initialize response")
	}
	if _, err := bridge.Message(t.Context(), connID, "ping", nil); err != nil {
		t.Fatalf("bridge ping failed: %v", err)
	}
	listRes, err := bridge.Message(t.Context(), connID, "tools/list", nil)
	if err != nil {
		t.Fatalf("bridge tools/list failed: %v", err)
	}
	if m, ok := listRes.(map[string]any); !ok || m["tools"] == nil {
		t.Fatalf("unexpected tools/list result: %+v", listRes)
	}
	if err := bridge.Disconnect(t.Context(), connID); err != nil {
		t.Fatalf("bridge Disconnect failed: %v", err)
	}
	if _, err := bridge.Message(t.Context(), connID, "ping", nil); err == nil {
		t.Fatal("expected error after disconnect")
	}
}

func TestACPBridgeAuthorizerBlocksDeniedToolCall(t *testing.T) {
	home := t.TempDir()
	dir := t.TempDir()
	pool := NewPool(nil, home, TrustAsk, 0, nil)
	bridge := pool.NewACPBridge(dir)
	bridge.mu.Lock()
	bridge.toolMap["browser_click"] = acpBridgedTool{server: "browser", tool: "click"}
	bridge.mu.Unlock()

	var seenServer, seenTool string
	bridge.SetAuthorizer(func(_ context.Context, server, tool string, _ []byte) error {
		seenServer = server
		seenTool = tool
		return errors.New("denied by user")
	})

	connID, err := bridge.Connect(t.Context(), "pinecode")
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	rawParams, _ := json.Marshal(map[string]any{"name": "browser_click", "arguments": map[string]any{"selector": "#ok"}})
	res, err := bridge.Message(t.Context(), connID, "tools/call", rawParams)
	if err != nil {
		t.Fatalf("tools/call returned rpc err: %v", err)
	}
	if seenServer != "browser" || seenTool != "click" {
		t.Fatalf("authorizer got (%q, %q), want (browser, click)", seenServer, seenTool)
	}
	m, ok := res.(map[string]any)
	if !ok || m["isError"] != true {
		t.Fatalf("expected isError=true payload on authorizer denial, got %+v", res)
	}
}
