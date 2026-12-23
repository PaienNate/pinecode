package model

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"auth/utils"
)

// openTestDB initializes a private database for one test.
func openTestDB(t *testing.T) {
	t.Helper()

	cfg := &utils.AppConfig{
		DSN:         filepath.Join(t.TempDir(), "store.db"),
		DBLogLevel:  1,
		AutoMigrate: true,
	}
	if err := DBInit(cfg); err != nil {
		t.Fatalf("DBInit: %v", err)
	}
	t.Cleanup(DBClose)
}

func TestMCPStoreRoundTripsDisabledTools(t *testing.T) {
	openTestDB(t)
	store := NewMCPStore()

	if err := store.SetDisabledTools("/work/a", "ide", []string{"write_file", "run"}); err != nil {
		t.Fatalf("set tools: %v", err)
	}

	states, err := store.ServerState("/work/a")
	if err != nil {
		t.Fatalf("state: %v", err)
	}

	state, ok := states["ide"]
	if !ok {
		t.Fatalf("state = %+v, want an entry for ide", states)
	}
	if len(state.DisabledTools) != 2 || state.DisabledTools[0] != "write_file" {
		t.Fatalf("tools = %v", state.DisabledTools)
	}
}

func TestMCPStoreIsolatesWorkspaces(t *testing.T) {
	openTestDB(t)
	store := NewMCPStore()

	if err := store.SetDisabledTools("/work/a", "ide", []string{"write_file"}); err != nil {
		t.Fatalf("set: %v", err)
	}

	other, _ := store.ServerState("/work/b")
	if _, ok := other["ide"]; ok {
		t.Fatalf("state leaked between workspaces: %+v", other)
	}
}

func TestMigrateMCPLegacyDisabledWritesBackToDeclarationFile(t *testing.T) {
	openTestDB(t)
	home := t.TempDir()
	workspace := t.TempDir()
	projectDir := filepath.Join(workspace, ".pinecode")
	if err := os.MkdirAll(projectDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	projectBody := `{"mcpServers": {"ide": {"command": "run"}}}`
	if err := os.WriteFile(filepath.Join(projectDir, "mcp.json"), []byte(projectBody), 0o644); err != nil {
		t.Fatalf("write project: %v", err)
	}
	globalBody := `{"mcpServers": {"shared": {"command": "run"}}}`
	if err := os.WriteFile(filepath.Join(home, "mcp.json"), []byte(globalBody), 0o644); err != nil {
		t.Fatalf("write global: %v", err)
	}

	if err := GetDB().Create(&MCPServerStateModel{WorkspaceID: workspace, Server: "ide", Disabled: true}).Error; err != nil {
		t.Fatalf("seed project: %v", err)
	}
	if err := GetDB().Create(&MCPServerStateModel{WorkspaceID: workspace, Server: "shared", Disabled: true}).Error; err != nil {
		t.Fatalf("seed global: %v", err)
	}

	migrated, err := MigrateMCPLegacyDisabled(home)
	if err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if migrated != 2 {
		t.Fatalf("migrated = %d, want 2", migrated)
	}
	projectRaw, _ := os.ReadFile(filepath.Join(projectDir, "mcp.json"))
	if !strings.Contains(string(projectRaw), `"disabled"`) {
		t.Fatalf("project file = %s, want disabled", projectRaw)
	}
	globalRaw, _ := os.ReadFile(filepath.Join(home, "mcp.json"))
	if !strings.Contains(string(globalRaw), `"disabled"`) {
		t.Fatalf("global file = %s, want disabled", globalRaw)
	}

	var remaining int64
	GetDB().Model(&MCPServerStateModel{}).Where("disabled = ?", true).Count(&remaining)
	if remaining != 0 {
		t.Fatalf("legacy disabled rows remaining = %d", remaining)
	}
}

func TestMCPStoreTreatsACorruptToolListAsNone(t *testing.T) {
	openTestDB(t)

	// A row written by something older or broken must not take the page down:
	// offering every tool is the recoverable direction.
	if err := GetDB().Create(&MCPServerStateModel{
		WorkspaceID:   "/work/a",
		Server:        "ide",
		DisabledTools: "{not json",
	}).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}

	states, err := NewMCPStore().ServerState("/work/a")
	if err != nil {
		t.Fatalf("state: %v", err)
	}
	if len(states["ide"].DisabledTools) != 0 {
		t.Fatalf("tools = %v, want none", states["ide"].DisabledTools)
	}
}
