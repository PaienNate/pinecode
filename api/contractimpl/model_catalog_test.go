package contractimpl

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ncruces/go-sqlite3/gormlite"
	"gorm.io/gorm"

	piagent "github.com/PaienNate/pineagent"

	"auth/api/contract"
	"auth/internal/core/agent"
	"auth/internal/core/prompts"
	"auth/internal/host/agentconfig"
	"auth/internal/llm/models"
	"auth/internal/workspace/tooling"
	"auth/internal/workspace/tools"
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
	// Layer 5: family heuristic (estimated=true, 1M) for an unlisted variant ID
	if w, est := effectiveWindow(agentconfig.ModelSettings{}, row, "gemini-4-xenon-unlisted"); w != 1_048_576 || !est {
		t.Fatalf("layer 5 gemini-4-xenon-unlisted: got (%d, %v)", w, est)
	}
	// Layer 6: unknown model falls back to 256K (estimated=true)
	if w, est := effectiveWindow(agentconfig.ModelSettings{}, row, "totally-unknown"); w != 256_000 || !est {
		t.Fatalf("layer 6 unknown: got (%d, %v)", w, est)
	}

	// Catalog-multimodal models default their config switch to on even before user overrides exist.
	cfg := modelConfigOf("prv_test/deepseek-v4-flash", agentconfig.ModelSettings{}, false, 1_048_576, catalogMultimodal("deepseek-v4-flash"))
	if cfg.Params.Multimodal == nil || !*cfg.Params.Multimodal {
		t.Fatalf("deepseek-v4-flash default multimodal = %v, want true", cfg.Params.Multimodal)
	}
	// modelDTO exposes full models.dev capabilities (modalities, output limit, family, release date, reasoning).
	dto := modelDTO(row, provider.Model{ID: "deepseek-v4-flash"}, agentconfig.ModelSettings{})
	if dto.Limit.Output <= 0 || dto.Family == nil || *dto.Family == "" || dto.Time.Released == 0 || !dto.Capabilities.Tools {
		t.Fatalf("modelDTO missing models.dev capabilities: %+v", dto)
	}
	if dto.Compatibility == nil || dto.Compatibility.ReasoningField == nil {
		t.Fatalf("modelDTO missing reasoning compatibility for deepseek-v4-flash: %+v", dto)
	}
	unknownCfg := modelConfigOf("prv_test/totally-unknown", agentconfig.ModelSettings{}, false, 0, catalogMultimodal("totally-unknown"))
	if unknownCfg.Params.Multimodal != nil {
		t.Fatalf("totally-unknown default multimodal = %v, want nil", *unknownCfg.Params.Multimodal)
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

func TestSessionSwitchModelClearsStaleACPContextUsage(t *testing.T) {
	db := openCatalogTestDB(t)
	sess := model.SessionModel{ID: "ses_acp_switch", Directory: "/tmp", Title: "Test"}
	if err := db.Create(&sess).Error; err != nil {
		t.Fatalf("create session: %v", err)
	}
	recordACPContextUsage(db, sess.ID, "prv_acp", "gemini-4-neon", 12345, 1_048_576)

	deps := Deps{DB: db, Runs: newRunRegistry()}
	if _, err := deps.sessionSwitchModel(&contract.SessionSwitchModelRequest{
		SessionID: "ses_acp_switch",
		Body: contract.SessionSwitchModelRequestBody{
			Model: contract.ModelRef{ID: "gpt", ProviderID: "prv_openai"},
		},
	}); err != nil {
		t.Fatalf("sessionSwitchModel: %v", err)
	}

	var updated model.SessionModel
	if err := db.Where("id = ?", sess.ID).First(&updated).Error; err != nil {
		t.Fatalf("reload session: %v", err)
	}
	var meta map[string]any
	if err := json.Unmarshal([]byte(updated.Metadata), &meta); err != nil {
		t.Fatalf("unmarshal metadata: %v", err)
	}
	if _, ok := meta["acpUsage"]; ok {
		t.Fatalf("acpUsage remained after switching model: %+v", meta)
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

func TestModelsDevRuntimeEnforcementAndPricing(t *testing.T) {
	if err := models.ConfigureStore(filepath.Join(t.TempDir(), "models-catalog.json")); err != nil {
		t.Fatalf("ConfigureStore: %v", err)
	}
	t.Cleanup(func() { _ = models.ConfigureStore("") })

	// 1. Reasoning options from models.dev drive variants (including non-prefix models like gemini-3.7-flash).
	googleRow := model.ProviderModel{ID: "prv_g", Type: "openai"}
	gemVariants := idsOf(modelVariantsFor(googleRow, "gemini-3.7-flash", agentconfig.ModelSettings{}))
	if len(gemVariants) < 3 || gemVariants[0] != "low" || gemVariants[1] != "medium" || gemVariants[2] != "high" {
		t.Fatalf("gemini-3.7-flash variants = %v, want [low medium high ...]", gemVariants)
	}
	// DeepSeek V4 Flash supports toggle, so off is offered automatically.
	dsRow := model.ProviderModel{ID: "prv_ds", Type: "deepseek"}
	dsVariants := idsOf(modelVariantsFor(dsRow, "deepseek-v4-flash", agentconfig.ModelSettings{}))
	hasOff := false
	for _, v := range dsVariants {
		if v == "off" {
			hasOff = true
		}
	}
	if !hasOff {
		t.Fatalf("deepseek-v4-flash variants = %v, expected off from models.dev toggle", dsVariants)
	}

	// 2. Import synthetic model with temperature:false, tool_call:false, max_tokens:4096, and distinct cache_write + reasoning pricing.
	raw := `{"testvendor":{"models":{"strict-reasoner":{
		"limit":{"context":128000,"output":4096},
		"temperature":false,
		"tool_call":false,
		"reasoning":true,
		"knowledge":"2026-01",
		"cost":{"input":2.0,"output":8.0,"reasoning":12.0,"cache_read":0.5,"cache_write":3.0}
	}}}}`
	if _, err := models.Import([]byte(raw), "merge"); err != nil {
		t.Fatalf("Import: %v", err)
	}

	in := providerInputFromRow(googleRow, "strict-reasoner", agentconfig.ModelSettings{
		Temperature: 0.7,
		MaxTokens:   99999,
	})
	if in.Temperature != 0 || in.TemperatureSet {
		t.Fatalf("temperature:false model kept temperature: %v (set=%v)", in.Temperature, in.TemperatureSet)
	}
	if in.MaxTokens != 4096 {
		t.Fatalf("max_tokens = %d, want clamped 4096", in.MaxTokens)
	}

	// 3. tool_call:false drops tools for non-ACP turns.
	dummyTools := []piagent.AgentTool{nil}
	if got := toolsForModel(piagent.ModelRef{ID: "strict-reasoner", API: "openai"}, dummyTools); len(got) != 0 {
		t.Fatalf("tool_call:false model still got %d tools", len(got))
	}
	if got := toolsForModel(piagent.ModelRef{ID: "deepseek-v4-flash", API: "deepseek"}, dummyTools); len(got) != 1 {
		t.Fatalf("tool_call:true model lost tools: got %d", len(got))
	}

	// 4. stepCostUSD uses cache_write (3.0) and reasoning (12.0) prices instead of input/output fallbacks.
	// disjointUsage subtracts CacheRead+CacheWrite from Input and Reasoning from Output.
	reasoningTokens := 1_000_000
	cost := stepCostUSD("strict-reasoner", piagent.Usage{
		Input:      3_000_000,
		Output:     2_000_000,
		Reasoning:  &reasoningTokens,
		CacheRead:  1_000_000,
		CacheWrite: 1_000_000,
	})
	// 2.0 + 8.0 + 12.0 + 0.5 + 3.0 = 25.5
	if cost < 25.499 || cost > 25.501 {
		t.Fatalf("stepCostUSD = %v, want 25.5", cost)
	}

	// 5. modelDTO exposes knowledge cutoff date.
	dto := modelDTO(googleRow, provider.Model{ID: "strict-reasoner"}, agentconfig.ModelSettings{})
	if dto.Knowledge == nil || *dto.Knowledge != "2026-01" {
		t.Fatalf("dto.Knowledge = %v, want 2026-01", dto.Knowledge)
	}
}

func TestModelProfile_PromptCatalogIntegration(t *testing.T) {
	env := &tooling.Env{CWD: t.TempDir()}
	fullLoadout := tools.Loadout(env, tools.Face{})
	leaderLoadout := tools.Loadout(env, tools.Face{Tools: agent.LeaderTools()})

	// 1. Codex / GPT-5 receives openai family prompt, apply_patch strategy, and full JSON schemas on standard tier.
	codexPrompt := promptWithCatalog("BASE", fullLoadout, "", models.ProfileFor("gpt-5.3-codex"), "", false)
	if !strings.Contains(codexPrompt, "# Completing the user's task") {
		t.Fatalf("codex prompt missing openai family prompt")
	}
	if !strings.Contains(codexPrompt, "<tool_guidance>") || !strings.Contains(codexPrompt, "`apply_patch`") {
		t.Fatalf("codex prompt missing apply_patch strategy")
	}
	if !strings.Contains(codexPrompt, "```json") {
		t.Fatalf("standard-tier prompt should include JSON tool schemas")
	}

	// 2. Explicit ModelSettings.Toolset overrides inferred strategy; custom base suppresses family prose.
	overriddenPrompt := promptWithCatalog("BASE", fullLoadout, "", models.ProfileFor("gpt-5.3-codex"), "hashline", true)
	if !strings.Contains(overriddenPrompt, "hashline") || strings.Contains(overriddenPrompt, "Prefer `apply_patch`") {
		t.Fatalf("explicit toolset=hashline did not override codex profile")
	}
	if strings.Contains(overriddenPrompt, "# Completing the user's task") {
		t.Fatalf("custom base override should suppress family prompt block")
	}

	// 3. Read-only leader tool face never receives write/edit/apply_patch guidance.
	leaderPrompt := promptWithCatalog("BASE", leaderLoadout, "", models.ProfileFor("gpt-5.3-codex"), "", false)
	for _, forbidden := range []string{"`apply_patch`", "`edit`", "`write`"} {
		if strings.Contains(leaderPrompt, forbidden) {
			t.Fatalf("leader read-only prompt should not mention %s", forbidden)
		}
	}

	// 4. Compact tier omits verbose JSON schema blocks and adds context_budget.
	compactProfile := models.ProfileFor("deepseek-v4-flash").WithContextWindow(32_768)
	compactPrompt := promptWithCatalog("BASE", fullLoadout, "", compactProfile, "", false)
	if !strings.Contains(compactPrompt, "<context_budget>") {
		t.Fatalf("compact prompt missing context_budget")
	}
	if strings.Contains(compactPrompt, "```json") {
		t.Fatalf("compact prompt should omit duplicated JSON schemas")
	}
	if !strings.Contains(compactPrompt, "- `edit`:") {
		t.Fatalf("compact prompt missing concise tool summary")
	}

	// 5. Default agent.md passes prompt settings template validation (only approved placeholders).
	if err := validateTemplate("agent", prompts.Default("agent")); err != nil {
		t.Fatalf("default agent.md failed validateTemplate: %v", err)
	}
	if err := validateTemplate("staff", prompts.Default(prompts.RoleStaff)); err != nil {
		t.Fatalf("default worker.md failed validateTemplate: %v", err)
	}
}
