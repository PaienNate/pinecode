package contractimpl_test

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humagin"
	"github.com/gin-gonic/gin"

	"auth/api/contract"
	"auth/api/contractimpl"
	"auth/internal/workspace/lsp"
	"auth/utils"
)

func TestLspListEnableDisableAndConfigSync(t *testing.T) {
	t.Chdir(t.TempDir())
	if _, err := utils.ReadConfig(); err != nil {
		t.Fatalf("read config: %v", err)
	}

	pool := lsp.NewPool(nil)
	dir := t.TempDir()
	db := newDB(t)

	app := gin.New()
	api := humagin.New(app, huma.DefaultConfig("lsp test", "0.0.1"))
	contract.RegisterAll(api, contractimpl.New(contractimpl.Deps{
		Directory: dir,
		Version:   "9.9.9-test",
		StartedAt: time.UnixMilli(1_700_000_000_000),
		DB:        db,
		LSP:       pool,
	}))

	// 1. Initial list has all built-in servers enabled.
	code, body := get(t, app, "/api/lsp")
	if code != http.StatusOK {
		t.Fatalf("GET /api/lsp status %d: %s", code, body)
	}
	var listResp contract.LspListResponseBody
	if err := json.Unmarshal(body, &listResp); err != nil {
		t.Fatalf("unmarshal list: %v", err)
	}
	if len(listResp.Data) < 5 {
		t.Fatalf("expected at least 5 built-in LSP servers, got %d", len(listResp.Data))
	}
	for _, item := range listResp.Data {
		if !item.Enabled {
			t.Fatalf("expected %s enabled initially, got %+v", item.ID, item)
		}
		if len(item.Extensions) == 0 {
			t.Fatalf("expected %s to report extensions", item.ID)
		}
	}

	// 2. Disable rust -> persisted in config, reflected in /api/lsp, /api/config, and pool.
	code, body = post(t, app, "/api/lsp/rust/disable", nil)
	if code != http.StatusOK && code != http.StatusNoContent {
		t.Fatalf("POST /api/lsp/rust/disable status %d: %s", code, body)
	}
	if !pool.IsDisabled("rust") {
		t.Fatal("expected pool to mark rust disabled")
	}

	code, body = get(t, app, "/api/lsp")
	if code != http.StatusOK {
		t.Fatalf("GET /api/lsp after disable status %d: %s", code, body)
	}
	if err := json.Unmarshal(body, &listResp); err != nil {
		t.Fatalf("unmarshal list after disable: %v", err)
	}
	foundRust := false
	for _, item := range listResp.Data {
		if item.ID == "rust" {
			foundRust = true
			if item.Enabled || item.Status != "disabled" {
				t.Fatalf("expected rust disabled, got %+v", item)
			}
		}
	}
	if !foundRust {
		t.Fatal("rust missing from /api/lsp")
	}

	// 3. /api/config reports info.lsp with rust disabled.
	code, body = get(t, app, "/api/config")
	if code != http.StatusOK {
		t.Fatalf("GET /api/config status %d: %s", code, body)
	}
	var cfgEntries []map[string]any
	if err := json.Unmarshal(body, &cfgEntries); err != nil {
		t.Fatalf("unmarshal config: %v", err)
	}
	if len(cfgEntries) == 0 {
		t.Fatal("expected config entry")
	}
	info, _ := cfgEntries[0]["info"].(map[string]any)
	lspMap, _ := info["lsp"].(map[string]any)
	rustCfg, _ := lspMap["rust"].(map[string]any)
	if disabled, _ := rustCfg["disabled"].(bool); !disabled {
		t.Fatalf("expected config info.lsp.rust.disabled=true, got %+v", rustCfg)
	}

	// 4. Re-enable rust.
	code, body = post(t, app, "/api/lsp/rust/enable", nil)
	if code != http.StatusOK && code != http.StatusNoContent {
		t.Fatalf("POST /api/lsp/rust/enable status %d: %s", code, body)
	}
	if pool.IsDisabled("rust") {
		t.Fatal("expected pool to re-enable rust")
	}

	// 5. Unknown server returns 404.
	code, _ = post(t, app, "/api/lsp/unknown-server/disable", nil)
	if code != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown server, got %d", code)
	}
}
