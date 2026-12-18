package contractimpl

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	piagent "github.com/PaienNate/pineagent"

	"auth/api/contract"
	"auth/internal/host/agentconfig"
	"auth/internal/host/doctor"
	"auth/internal/llm"
	"auth/internal/workspace/tooling"
	"auth/internal/workspace/tools"
	"auth/model"
	"auth/service/provider"

	"github.com/ncruces/go-sqlite3/gormlite"
	"gorm.io/gorm"
)

func openFeatureTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(gormlite.Open(filepath.Join(t.TempDir(), "test.db")), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&model.ProviderModel{}); err != nil {
		t.Fatalf("migrate provider: %v", err)
	}
	return db
}

func TestFallbackChainFailoverFromBrokenPrimaryToWorkingBackup(t *testing.T) {
	brokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":{"message":"invalid api key"}}`, http.StatusUnauthorized)
	}))
	defer brokenSrv.Close()

	healthySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w,
			"data: {\"id\":\"chatcmpl-1\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"backup-ok\"},\"finish_reason\":null}]}\n\n"+
				"data: {\"id\":\"chatcmpl-1\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":5,\"completion_tokens\":2,\"total_tokens\":7}}\n\n"+
				"data: [DONE]\n\n",
		)
	}))
	defer healthySrv.Close()

	primaryRow := model.ProviderModel{
		ID:      "prv_primary",
		Name:    "primary",
		Type:    "openai",
		APIKey:  "sk-primary",
		BaseURL: brokenSrv.URL + "/v1",
		Enabled: true,
	}
	backupRow := model.ProviderModel{
		ID:      "prv_backup",
		Name:    "backup",
		Type:    "openai",
		APIKey:  "sk-backup",
		BaseURL: healthySrv.URL + "/v1",
		Enabled: true,
	}

	resolver := newModelResolver([]model.ProviderModel{primaryRow, backupRow}, "")
	var fallbackFrom, fallbackTo string
	resolver.setOnFallback(func(from, to string, _ error) {
		fallbackFrom = from
		fallbackTo = to
	})

	primarySettings := agentconfig.ModelSettings{
		FallbackModels: []string{"prv_backup/backup-model"},
	}
	rawPrimary, err := llm.NewProvider(providerInputFromRow(primaryRow, "primary-model", primarySettings))
	if err != nil {
		t.Fatalf("build primary provider: %v", err)
	}
	wrapped := resolver.wrapWithFallbacks(primaryRow, "primary-model", primarySettings, rawPrimary)

	var text strings.Builder
	resp, err := wrapped.Stream(context.Background(), []llm.Message{{Role: llm.RoleUser, Content: "hi"}}, nil, func(chunk llm.StreamChunk) {
		text.WriteString(chunk.TextDelta)
	})
	if err != nil {
		t.Fatalf("fallback stream failed: %v", err)
	}
	if resp == nil || (text.String() != "backup-ok" && resp.Content != "backup-ok") {
		t.Fatalf("got text=%q content=%q, want %q", text.String(), resp.Content, "backup-ok")
	}
	if fallbackFrom != "prv_primary/primary-model" || fallbackTo != "prv_backup/backup-model" {
		t.Fatalf("unexpected fallback callback: from=%q to=%q", fallbackFrom, fallbackTo)
	}
}

func TestDoctorRunAndListEndpoints(t *testing.T) {
	mockSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Stream   bool `json:"stream"`
			Messages []struct {
				Role    string `json:"role"`
				Content any    `json:"content"`
			} `json:"messages"`
			Tools []any `json:"tools"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)

		// Check 1: streaming
		if body.Stream {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprint(w,
				"data: {\"id\":\"c1\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"pong\"},\"finish_reason\":null}]}\n\n"+
					"data: {\"id\":\"c1\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":5,\"completion_tokens\":1}}\n\n"+
					"data: [DONE]\n\n",
			)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		// Check 4: parallel tool calls
		if len(body.Tools) >= 2 {
			_, _ = fmt.Fprint(w, `{"id":"c4","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","tool_calls":[{"id":"call_a","type":"function","function":{"name":"alpha_ping","arguments":"{\"label\":\"a\"}"}},{"id":"call_b","type":"function","function":{"name":"beta_ping","arguments":"{\"label\":\"b\"}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":10,"completion_tokens":8}}`)
			return
		}
		// Check 3: single tool call
		if len(body.Tools) == 1 {
			_, _ = fmt.Fprint(w, `{"id":"c3","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","tool_calls":[{"id":"call_1","type":"function","function":{"name":"echo_ping","arguments":"{\"message\":\"hello\"}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":10,"completion_tokens":5}}`)
			return
		}
		// Check 2: system prompt sentinel
		for _, m := range body.Messages {
			if m.Role == "system" {
				if s, ok := m.Content.(string); ok && strings.Contains(s, "PINECODE_OK") {
					_, _ = fmt.Fprint(w, `{"id":"c2","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"PINECODE_OK"},"finish_reason":"stop"}],"usage":{"prompt_tokens":8,"completion_tokens":3}}`)
					return
				}
			}
		}
		_, _ = fmt.Fprint(w, `{"id":"c0","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
	}))
	defer mockSrv.Close()

	db := openFeatureTestDB(t)
	row := model.ProviderModel{
		ID:      "prv_doc",
		Name:    "doc-provider",
		Type:    "openai",
		APIKey:  "sk-doc",
		BaseURL: mockSrv.URL + "/v1",
		Enabled: true,
		Models:  `[{"id":"mock-1","name":"Mock 1"}]`,
	}
	if err := db.Create(&row).Error; err != nil {
		t.Fatalf("create provider: %v", err)
	}
	if _, err := provider.List(db); err != nil {
		t.Fatalf("list provider: %v", err)
	}

	deps := Deps{
		DB:     db,
		Doctor: doctor.NewStore(filepath.Join(t.TempDir(), "doctor.json")),
	}
	req := &contract.ModelDoctorRunRequest{}
	req.Body.Model = "prv_doc/mock-1"

	resAny, err := deps.modelDoctorRun(context.Background(), req)
	if err != nil {
		t.Fatalf("modelDoctorRun: %v", err)
	}
	res := resAny.(*contract.ModelDoctorRunResponse)
	if !res.Body.Data.AllOK {
		t.Fatalf("expected AllOK=true, got checks: %+v", res.Body.Data.Checks)
	}
	if len(res.Body.Data.Checks) != 4 {
		t.Fatalf("expected 4 checks, got %d", len(res.Body.Data.Checks))
	}

	listAny, err := deps.modelDoctorList()
	if err != nil {
		t.Fatalf("modelDoctorList: %v", err)
	}
	list := listAny.(*contract.ModelDoctorListResponse)
	if len(list.Body.Data) != 1 || list.Body.Data[0].Model != "prv_doc/mock-1" {
		t.Fatalf("unexpected cached doctor list: %+v", list.Body.Data)
	}
}

func TestLocalDetectEndpointReturnsEnvelope(t *testing.T) {
	resAny, err := (Deps{}).providerLocalDetect(context.Background())
	if err != nil {
		t.Fatalf("providerLocalDetect: %v", err)
	}
	res, ok := resAny.(*contract.ProviderLocalDetectResponse)
	if !ok {
		t.Fatalf("unexpected type %T", resAny)
	}
	if res.Body.Servers == nil {
		t.Fatal("expected non-nil Servers slice")
	}
}

func TestPlanModeAllowsReadOnlyLSPToolsOnly(t *testing.T) {
	env := &tooling.Env{CWD: t.TempDir(), PlanMode: true}
	full := tools.Loadout(env, tools.Face{})
	_, restricted := enterPlanToolSurface(full, env)

	has := func(list []piagent.AgentTool, name string) bool {
		for _, tool := range list {
			if tool.Name() == name {
				return true
			}
		}
		return false
	}

	for _, allowed := range []string{"lsp_goto_definition", "lsp_find_references", "lsp_diagnostics"} {
		if !has(restricted, allowed) {
			t.Fatalf("plan mode must include read-only LSP tool %q", allowed)
		}
	}
	if has(restricted, "lsp_rename") {
		t.Fatal("plan mode must NOT expose mutating tool lsp_rename")
	}
}
