package mcp

// A live end-to-end check against a real MCP server: declaration file, trust,
// spawn, handshake, catalog, name composition and a real tool call, all through
// the production path. It runs only when PINECODE_MCP_PROBE names a command, so
// the ordinary test run never spawns an editor's server.

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	piagent "github.com/PaienNate/pineagent"

	"auth/internal/workspace/tooling"
)

func TestLiveServerThroughThePool(t *testing.T) {
	command := os.Getenv("PINECODE_MCP_PROBE")
	if command == "" {
		t.Skip("PINECODE_MCP_PROBE is not set")
	}
	workspace := os.Getenv("PINECODE_MCP_PROBE_CWD")
	if workspace == "" {
		t.Skip("PINECODE_MCP_PROBE_CWD is not set")
	}

	home := t.TempDir()
	declaration := map[string]any{
		"mcpServers": map[string]any{
			"goland": map[string]any{
				"type":    "stdio",
				"command": command,
				"args":    []string{"stdioMcpServer"},
				"env": map[string]string{
					"IJ_MCP_SERVER_PROJECT_PATH": workspace,
					"IJ_MCP_SERVER_PORT":         "64422",
				},
			},
		},
	}
	body, err := json.Marshal(declaration)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	if err := os.WriteFile(filepath.Join(home, "mcp.json"), body, 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	pool := &Pool{
		entries: make(map[string]*entry),
		log:     slog.New(slog.DiscardHandler),
		home:    home,
		trust:   TrustAllow,
		idle:    time.Minute,
		dial:    dialStdio,
	}
	t.Cleanup(pool.Close)

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	pool.Flush(ctx, workspace)

	tools := pool.Tools(workspace)
	if len(tools) == 0 {
		t.Fatalf("no tools; servers = %+v", pool.Servers(workspace))
	}
	t.Logf("tools: %d", len(tools))

	// Every registered name must be something a provider accepts, and must carry
	// the server prefix, across all 43 of a real IDE server's tools.
	for _, tool := range tools {
		name := ToolName(tool.Server, tool.Name)
		if len(name) > maxToolNameLength {
			t.Fatalf("%q is %d characters", name, len(name))
		}
		for _, char := range name {
			allowed := (char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z') ||
				(char >= '0' && char <= '9') || char == '_' || char == '-'
			if !allowed {
				t.Fatalf("%q carries %q, which a provider refuses", name, char)
			}
		}
	}
	t.Logf("first three names: %q %q %q",
		ToolName(tools[0].Server, tools[0].Name),
		ToolName(tools[1].Server, tools[1].Name),
		ToolName(tools[2].Server, tools[2].Name))

	// A real call through the adapter, which is the whole integration: an
	// AgentTool executing against a live server.
	adapted := Tools(pool, workspace, &tooling.Env{SessionDir: t.TempDir()})

	var chosen *Tool
	for _, tool := range adapted {
		if typed, ok := tool.(*Tool); ok && typed.info.Name == "get_all_open_file_paths" {
			chosen = typed
			break
		}
	}
	if chosen == nil {
		t.Skip("the server does not offer get_all_open_file_paths")
	}

	result, err := chosen.Execute(ctx, piagent.ToolCall{}, json.RawMessage(`{}`), nil)
	if err != nil {
		t.Fatalf("Execute returned a Go error: %v", err)
	}
	if result.IsError {
		t.Fatalf("call failed: %+v", result.Content)
	}
	t.Logf("call %s -> %d block(s): %.200s", chosen.Name(), len(result.Content), textOf(result.Content))

	servers := pool.Servers(workspace)
	if len(servers) != 1 || servers[0].Status.Status != StatusConnected {
		t.Fatalf("servers = %+v", servers)
	}
	t.Logf("server: %s %q", servers[0].Name, servers[0].Title)

	// The catalog must survive a reload without asking again: a receipt recorded
	// an approval only for project declarations, and this one is global.
	if problems := pool.Problems(workspace); len(problems) != 0 {
		t.Fatalf("problems = %+v", problems)
	}
}
