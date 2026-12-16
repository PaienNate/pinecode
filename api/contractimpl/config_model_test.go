package contractimpl_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"auth/api/contract"
	"auth/api/contractimpl"
	"auth/utils"
)

func TestExperimentalConfigUpdateDefaultModelSetAndClear(t *testing.T) {
	tmpDir := t.TempDir()
	t.Chdir(tmpDir)
	if err := os.MkdirAll(filepath.Join(tmpDir, "data"), 0o750); err != nil {
		t.Fatalf("mkdir data: %v", err)
	}
	prevCfg := utils.Current()
	t.Cleanup(func() {
		_ = utils.WriteConfig(prevCfg)
	})

	handler := contractimpl.New(contractimpl.Deps{
		Directory: tmpDir,
	})
	ctx := context.Background()

	// 1. Set default model with providerID/modelID#variant.
	setVal := contract.ConfigModelShort("prv_acp/gemini-4-neon#high")
	if _, err := handler(ctx, "experimental.config.update", &contract.ExperimentalConfigUpdateRequest{
		Body: contract.ConfigPatch{Model: &setVal},
	}); err != nil {
		t.Fatalf("set default model: %v", err)
	}
	gotCfg := utils.Current()
	if gotCfg.Agent.Model.ProviderID != "prv_acp" || gotCfg.Agent.Model.ID != "gemini-4-neon" || gotCfg.Agent.Model.Variant != "high" {
		t.Fatalf("unexpected Agent.Model after set: %+v", gotCfg.Agent.Model)
	}

	// 2. Support model IDs containing slashes (e.g. Qwen/Qwen3.8-Flash).
	nestedVal := contract.ConfigModelShort("prv_open/Qwen/Qwen3.8-Flash")
	if _, err := handler(ctx, "experimental.config.update", &contract.ExperimentalConfigUpdateRequest{
		Body: contract.ConfigPatch{Model: &nestedVal},
	}); err != nil {
		t.Fatalf("set nested model: %v", err)
	}
	gotCfg = utils.Current()
	if gotCfg.Agent.Model.ProviderID != "prv_open" || gotCfg.Agent.Model.ID != "Qwen/Qwen3.8-Flash" || gotCfg.Agent.Model.Variant != "" {
		t.Fatalf("unexpected Agent.Model for nested slash id: %+v", gotCfg.Agent.Model)
	}

	// 3. Reject malformed model string without provider prefix.
	badVal := contract.ConfigModelShort("bare-model-only")
	if _, err := handler(ctx, "experimental.config.update", &contract.ExperimentalConfigUpdateRequest{
		Body: contract.ConfigPatch{Model: &badVal},
	}); err == nil {
		t.Fatalf("expected error for malformed default model")
	}

	// 4. Empty string clears Agent.Model so new chats follow recent model again.
	emptyVal := contract.ConfigModelShort("")
	if _, err := handler(ctx, "experimental.config.update", &contract.ExperimentalConfigUpdateRequest{
		Body: contract.ConfigPatch{Model: &emptyVal},
	}); err != nil {
		t.Fatalf("clear default model: %v", err)
	}
	gotCfg = utils.Current()
	if gotCfg.Agent.Model.ProviderID != "" || gotCfg.Agent.Model.ID != "" || gotCfg.Agent.Model.Variant != "" {
		t.Fatalf("expected cleared Agent.Model, got %+v", gotCfg.Agent.Model)
	}

	raw, err := handler(ctx, "config.get", nil)
	if err != nil {
		t.Fatalf("config.get: %v", err)
	}
	resp, ok := raw.(*contract.ConfigGetResponse)
	if !ok || len(resp.Body) == 0 {
		t.Fatalf("unexpected config.get response: %#v", raw)
	}
	doc, ok := resp.Body[0].Value.(contract.ConfigDocumentEncoded)
	if !ok {
		t.Fatalf("expected ConfigDocumentEncoded, got %T", resp.Body[0].Value)
	}
	if doc.Info.Model != nil {
		t.Fatalf("expected info.model omitted after clearing, got %#v", doc.Info.Model)
	}
}
