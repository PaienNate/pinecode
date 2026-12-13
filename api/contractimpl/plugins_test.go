package contractimpl_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humagin"
	"github.com/gin-gonic/gin"

	"auth/api/contract"
	"auth/api/contractimpl"
	"auth/internal/workspace/mcp"
	"auth/internal/workspace/plugins"
	"auth/utils"
)

func TestAgentPluginLifecycleIntegratesSkillsCommandsAndMCP(t *testing.T) {
	t.Chdir(t.TempDir())
	if _, err := utils.ReadConfig(); err != nil {
		t.Fatalf("read config: %v", err)
	}

	home := t.TempDir()
	workspace := t.TempDir()
	db := newDB(t)
	mcpPool := mcp.NewPool(nil, home, mcp.TrustAsk, 30*time.Second, nil)
	pluginMgr := plugins.NewManager(home, plugins.WithExternalGlobalDirs())

	app := gin.New()
	api := humagin.New(app, huma.DefaultConfig("plugins test", "0.0.1"))
	contract.RegisterAll(api, contractimpl.New(contractimpl.Deps{
		Directory: workspace,
		Version:   "9.9.9-test",
		StartedAt: time.UnixMilli(1_700_000_000_000),
		DB:        db,
		MCP:       mcpPool,
		Plugins:   pluginMgr,
	}))

	// Build a sample Claude Code plugin on disk.
	srcDir := filepath.Join(t.TempDir(), "demo-pack")
	writePluginFixture(t, filepath.Join(srcDir, ".claude-plugin", "plugin.json"), `{
		"name": "demo-pack",
		"version": "1.0.0",
		"description": "Demo Agent Plugin"
	}`)
	writePluginFixture(t, filepath.Join(srcDir, "skills", "demo-skill", "SKILL.md"), "---\nname: demo-skill\ndescription: A plugin skill\n---\nFollow demo guidelines.\n")
	writePluginFixture(t, filepath.Join(srcDir, "commands", "demo-cmd.md"), "---\ndescription: Run demo command\n---\nRun demo now.\n")
	writePluginFixture(t, filepath.Join(srcDir, ".mcp.json"), `{
		"mcpServers": {
			"demo-mcp": {
				"type": "http",
				"url": "https://demo.example.com/mcp"
			}
		}
	}`)

	// 1. Inspect source.
	code, body := post(t, app, "/api/plugin/inspect", map[string]any{"source": srcDir})
	if code != http.StatusOK {
		t.Fatalf("POST /api/plugin/inspect status %d: %s", code, body)
	}
	var inspectResp contract.PluginInspectResponseBody
	if err := json.Unmarshal(body, &inspectResp); err != nil {
		t.Fatalf("unmarshal inspect: %v", err)
	}
	if inspectResp.Data.Kind != "plugin" || inspectResp.Data.Plugin == nil || inspectResp.Data.Plugin.Name != "demo-pack" {
		t.Fatalf("unexpected inspect response: %+v", inspectResp.Data)
	}

	// 2. Install plugin.
	code, body = post(t, app, "/api/plugin/install", map[string]any{"source": srcDir})
	if code != http.StatusOK {
		t.Fatalf("POST /api/plugin/install status %d: %s", code, body)
	}
	var installResp contract.PluginInstallResponseBody
	if err := json.Unmarshal(body, &installResp); err != nil {
		t.Fatalf("unmarshal install: %v", err)
	}
	pluginID := installResp.Data.ID
	if !installResp.Data.Enabled || len(installResp.Data.Skills) != 1 || len(installResp.Data.Commands) != 1 || len(installResp.Data.MCPServers) != 1 {
		t.Fatalf("unexpected installed plugin: %+v", installResp.Data)
	}

	// 3. Verify plugin contributes to /api/skill, /api/command, and /api/mcp.
	if !hasSkill(t, app, "demo-skill") {
		t.Fatal("expected demo-skill from enabled plugin in GET /api/skill")
	}
	if !hasCommand(t, app, "demo-cmd") {
		t.Fatal("expected demo-cmd from enabled plugin in GET /api/command")
	}
	if !hasMCPServer(t, app, "demo-mcp") {
		t.Fatal("expected demo-mcp from enabled plugin in GET /api/mcp")
	}

	// 4. Disable plugin -> contributions disappear.
	code, body = post(t, app, "/api/plugin/"+pluginID+"/disable", nil)
	if code != http.StatusOK {
		t.Fatalf("POST /api/plugin/{id}/disable status %d: %s", code, body)
	}
	if hasSkill(t, app, "demo-skill") {
		t.Fatal("disabled plugin skill should not appear in GET /api/skill")
	}
	if hasCommand(t, app, "demo-cmd") {
		t.Fatal("disabled plugin command should not appear in GET /api/command")
	}
	if hasMCPServer(t, app, "demo-mcp") {
		t.Fatal("disabled plugin MCP should not appear in GET /api/mcp")
	}

	// 5. Re-enable plugin -> contributions return.
	code, body = post(t, app, "/api/plugin/"+pluginID+"/enable", nil)
	if code != http.StatusOK {
		t.Fatalf("POST /api/plugin/{id}/enable status %d: %s", code, body)
	}
	if !hasSkill(t, app, "demo-skill") {
		t.Fatal("re-enabled plugin skill should appear in GET /api/skill")
	}

	// 6. Remove plugin -> list is empty.
	req := httptest.NewRequest(http.MethodDelete, "/api/plugin/"+pluginID, nil)
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK && rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE /api/plugin/{id} status %d: %s", rec.Code, rec.Body.String())
	}

	code, body = get(t, app, "/api/plugin")
	if code != http.StatusOK {
		t.Fatalf("GET /api/plugin status %d: %s", code, body)
	}
	var listResp contract.PluginListResponseBody
	if err := json.Unmarshal(body, &listResp); err != nil {
		t.Fatalf("unmarshal plugin list: %v", err)
	}
	if len(listResp.Data) != 0 {
		t.Fatalf("expected 0 plugins after remove, got %d", len(listResp.Data))
	}
}

func writePluginFixture(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func hasSkill(t *testing.T, app *gin.Engine, name string) bool {
	t.Helper()
	code, body := get(t, app, "/api/skill")
	if code != http.StatusOK {
		t.Fatalf("GET /api/skill status %d: %s", code, body)
	}
	var resp contract.SkillListResponseBody
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatalf("unmarshal skills: %v", err)
	}
	for _, s := range resp.Data {
		if string(s.Name) == name {
			return true
		}
	}
	return false
}

func hasCommand(t *testing.T, app *gin.Engine, name string) bool {
	t.Helper()
	code, body := get(t, app, "/api/command")
	if code != http.StatusOK {
		t.Fatalf("GET /api/command status %d: %s", code, body)
	}
	var resp contract.CommandListResponseBody
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatalf("unmarshal commands: %v", err)
	}
	for _, c := range resp.Data {
		if c.Name == name {
			return true
		}
	}
	return false
}

func hasMCPServer(t *testing.T, app *gin.Engine, name string) bool {
	t.Helper()
	code, body := get(t, app, "/api/mcp")
	if code != http.StatusOK {
		t.Fatalf("GET /api/mcp status %d: %s", code, body)
	}
	var resp struct {
		Data []struct {
			Name string `json:"name"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatalf("unmarshal mcp: %v", err)
	}
	for _, s := range resp.Data {
		if s.Name == name {
			return true
		}
	}
	return false
}
