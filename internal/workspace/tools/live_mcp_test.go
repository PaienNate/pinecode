package tools

// A live check that a real MCP server's tools reach the agent's loadout, through
// the same wiring a turn uses: the declaration file, the pool, the bounded flush,
// and the append in Loadout. It runs only when PINECODE_MCP_PROBE names a command.

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"auth/internal/workspace/mcp"
	"auth/internal/workspace/tooling"
)

func TestLiveLoadoutCarriesMCPServerTools(t *testing.T) {
	command := os.Getenv("PINECODE_MCP_PROBE")
	workspace := os.Getenv("PINECODE_MCP_PROBE_CWD")
	if command == "" || workspace == "" {
		t.Skip("PINECODE_MCP_PROBE or PINECODE_MCP_PROBE_CWD is not set")
	}

	// The pool reads its home from the environment on first use, so pointing the
	// home at a temporary directory gives this test its own declarations.
	home := t.TempDir()
	t.Setenv("PINECODE_HOME", home)
	t.Setenv("CODDY_HOME", "")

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

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	t.Cleanup(mcp.CloseShared)

	// What a turn does before it asks for its tools.
	started := time.Now()
	mcp.Flush(ctx, workspace)
	t.Logf("flush took %s", time.Since(started))

	env := &tooling.Env{CWD: workspace}
	loadout := Loadout(env, Face{})

	var mcpTools []string
	for _, tool := range loadout {
		if strings.HasPrefix(tool.Name(), "goland_") {
			mcpTools = append(mcpTools, tool.Name())
		}
	}
	if len(mcpTools) == 0 {
		t.Fatalf("no MCP tools in a loadout of %d tools", len(loadout))
	}
	sample := mcpTools
	if len(sample) > 3 {
		sample = sample[:3]
	}
	t.Logf("loadout: %d tools, %d from MCP, e.g. %v", len(loadout), len(mcpTools), sample)

	// The whole list must stay inside what a provider accepts.
	for _, tool := range loadout {
		if len(tool.Name()) > 64 {
			t.Fatalf("%q is %d characters, which a provider refuses", tool.Name(), len(tool.Name()))
		}
		if len(tool.Parameters()) == 0 {
			t.Fatalf("%q has no parameters schema", tool.Name())
		}
	}

	// A built-in must still be there: the append may not displace anything.
	names := make(map[string]bool, len(loadout))
	for _, tool := range loadout {
		names[tool.Name()] = true
	}
	for _, name := range []string{"read", "shell", "skill"} {
		if !names[name] {
			t.Fatalf("%q went missing from the loadout", name)
		}
	}
}
