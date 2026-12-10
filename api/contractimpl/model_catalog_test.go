package contractimpl

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/ncruces/go-sqlite3/gormlite"
	"gorm.io/gorm"

	"auth/api/contract"
	"auth/internal/agentconfig"
	"auth/internal/llm/models"
	"auth/model"
	"auth/service/provider"
)

func openCatalogTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(gormlite.Open(filepath.Join(t.TempDir(), "test.db")), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&model.ProviderModel{}, &model.SessionModel{}); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	return db
}

func TestEffectiveWindowSixLayers(t *testing.T) {
	if err := models.ConfigureStore(filepath.Join(t.TempDir(), "models-catalog.json")); err != nil {
		t.Fatalf("ConfigureStore: %v", err)
	}
	t.Cleanup(func() { _ = models.ConfigureStore("") })

	row := model.ProviderModel{
		ID:             "prv_test",
		Name:           "relay",
		Type:           "openai",
		SelectedModels: `[{"id":"reported-model","context_window":400000},{"id":"claude-opus-5.5"},{"id":"deepseek-v4.1-flash-Uncensored"},{"id":"gemini-4-neon"},{"id":"totally-unknown"}]`,
	}

	// Layer 1: user override wins
	if w, est := effectiveWindow(agentconfig.ModelSettings{MaxContextTokens: 512_000}, row, "reported-model"); w != 512_000 || est {
		t.Fatalf("layer 1 override: got (%d, %v)", w, est)
	}
	// Layer 2: provider-reported / ACP-learned window
	if w, est := effectiveWindow(agentconfig.ModelSettings{}, row, "reported-model"); w != 400_000 || est {
		t.Fatalf("layer 2 reported: got (%d, %v)", w, est)
	}
	// Layer 3+4: catalog normalized match (dot vs hyphen, uppercase/suffix)
	if w, est := effectiveWindow(agentconfig.ModelSettings{}, row, "claude-opus-5.5"); w != 1_000_000 || est {
		t.Fatalf("layer 4 claude-opus-5.5: got (%d, %v)", w, est)
	}
	if w, est := effectiveWindow(agentconfig.ModelSettings{}, row, "deepseek-v4.1-flash-Uncensored"); w != 1_000_000 || est {
		t.Fatalf("layer 4 deepseek-v4.1-flash-Uncensored: got (%d, %v)", w, est)
	}
	// Layer 5: family heuristic (estimated=true, 1M)
	if w, est := effectiveWindow(agentconfig.ModelSettings{}, row, "gemini-4-neon"); w != 1_048_576 || !est {
		t.Fatalf("layer 5 gemini-4-neon: got (%d, %v)", w, est)
	}
	// Layer 6: unknown model falls back to 256K (estimated=true)
	if w, est := effectiveWindow(agentconfig.ModelSettings{}, row, "totally-unknown"); w != 256_000 || !est {
		t.Fatalf("layer 6 unknown: got (%d, %v)", w, est)
	}
}

func TestRecordACPContextUsageLearnsWindow(t *testing.T) {
	db := openCatalogTestDB(t)
	row := model.ProviderModel{
		ID:             "prv_acp",
		Name:           "geminiacp",
		Type:           "acp",
		Enabled:        true,
		SelectedModels: `[{"id":"gemini-4-neon","name":"Gemini 4 Neon"}]`,
		Models:         `[{"id":"gemini-4-neon","name":"Gemini 4 Neon"}]`,
	}
	if err := db.Create(&row).Error; err != nil {
		t.Fatalf("create provider: %v", err)
	}
	sess := model.SessionModel{
		ID:        "ses_acp_test",
		Directory: "/tmp",
		Title:     "Test",
	}
	if err := db.Create(&sess).Error; err != nil {
		t.Fatalf("create session: %v", err)
	}

	recordACPContextUsage(db, sess.ID, row.ID, "gemini-4-neon", 12345, 1_048_576)

	var updatedProv model.ProviderModel
	if err := db.Where("id = ?", row.ID).First(&updatedProv).Error; err != nil {
		t.Fatalf("reload provider: %v", err)
	}
	if got := provider.Window(updatedProv, "gemini-4-neon"); got != 1_048_576 {
		t.Fatalf("learned provider.Window = %d, want 1048576", got)
	}
	// Once learned onto the provider row, effectiveWindow reports estimated=false.
	if w, est := effectiveWindow(agentconfig.ModelSettings{}, updatedProv, "gemini-4-neon"); w != 1_048_576 || est {
		t.Fatalf("after ACP learn effectiveWindow = (%d, %v), want (1048576, false)", w, est)
	}

	var updatedSess model.SessionModel
	if err := db.Where("id = ?", sess.ID).First(&updatedSess).Error; err != nil {
		t.Fatalf("reload session: %v", err)
	}
	var meta map[string]any
	if err := json.Unmarshal([]byte(updatedSess.Metadata), &meta); err != nil {
		t.Fatalf("unmarshal metadata: %v", err)
	}
	acpUsage, ok := meta["acpUsage"].(map[string]any)
	if !ok || int(acpUsage["used"].(float64)) != 12345 || int(acpUsage["size"].(float64)) != 1_048_576 {
		t.Fatalf("unexpected acpUsage metadata: %+v", meta)
	}
}

func TestModelCatalogHandlersSyncImportExportReset(t *testing.T) {
	if err := models.ConfigureStore(filepath.Join(t.TempDir(), "models-catalog.json")); err != nil {
		t.Fatalf("ConfigureStore: %v", err)
	}
	t.Cleanup(func() { _ = models.ConfigureStore("") })

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"baidu": {
				"models": {
					"ernie-5.5-flash-preview": {
						"limit": {"context": 384000, "output": 32768},
						"modalities": {"input": ["text"]}
					}
				}
			}
		}`))
	}))
	defer srv.Close()

	d := Deps{Lifetime: context.Background()}

	// Import
	importReq := &contract.ModelCatalogImportRequest{}
	importReq.Body.Raw = `{"version":1,"models":{"ernie-5.5-flash-preview":{"context_window":512000,"max_tokens":32000}}}`
	importReq.Body.Mode = "merge"
	stResp, err := d.modelCatalogImport(importReq)
	if err != nil {
		t.Fatalf("modelCatalogImport: %v", err)
	}
	if stResp.Body.Source != "imported" || stResp.Body.DefaultContextWindow != 256_000 {
		t.Fatalf("unexpected import status: %+v", stResp.Body)
	}

	// Export
	expResp, err := d.modelCatalogExport()
	if err != nil {
		t.Fatalf("modelCatalogExport: %v", err)
	}
	if got := expResp.Body.Models["ernie-5.5-flash-preview"].ContextWindow; got != 512_000 {
		t.Fatalf("exported ernie-5.5-flash-preview = %d, want 512000", got)
	}

	// Reset
	resetResp, err := d.modelCatalogReset()
	if err != nil {
		t.Fatalf("modelCatalogReset: %v", err)
	}
	if resetResp.Body.Source != "embedded" || resetResp.Body.OverrideCount != 0 {
		t.Fatalf("unexpected reset status: %+v", resetResp.Body)
	}

	// Direct SyncNow via custom URL
	if _, err := models.SyncNow(context.Background(), srv.URL); err != nil {
		t.Fatalf("SyncNow: %v", err)
	}
	getResp, err := d.modelCatalogGet()
	if err != nil {
		t.Fatalf("modelCatalogGet: %v", err)
	}
	if getResp.Body.Source != "models.dev" || getResp.Body.OverrideCount != 1 {
		t.Fatalf("unexpected get status: %+v", getResp.Body)
	}
}
