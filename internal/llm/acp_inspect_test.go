package llm

import (
	"context"
	"flag"
	"path/filepath"
	"reflect"
	"testing"

	"auth/internal/host/config"
	"auth/internal/llm/acptest"
)

func TestHelperACPAgent(t *testing.T) {
	acptest.Main(flag.Args())
}

func TestInspectACPExtractsModelsThoughtsModesAndAuth(t *testing.T) {
	defer StopACPAgents()

	script := acptest.Script{
		Name:          "fake-acp",
		Log:           filepath.Join(t.TempDir(), "agent.log"),
		AuthMethods:   []string{"oauth", "api-key"},
		Modes:         []string{"default", "plan", "auto"},
		Models:        []string{"gemini-4-neon", "gemini-4-carbon"},
		ThoughtLevels: []string{"low", "medium", "high", "xhigh"},
		Close:         true,
	}
	cmd, args := acptest.Command(t, script)

	res, err := InspectACP(context.Background(), ProviderInput{
		Name: "fake-acp-test",
		Type: "acp",
		ACP: &config.ACPProviderConfig{
			Command: cmd,
			Args:    args,
		},
	})
	if err != nil {
		t.Fatalf("InspectACP: %v", err)
	}
	if res.CurrentModel != "gemini-4-neon" {
		t.Fatalf("CurrentModel = %q, want gemini-4-neon", res.CurrentModel)
	}
	if res.CurrentMode != "default" {
		t.Fatalf("CurrentMode = %q, want default", res.CurrentMode)
	}
	wantAuth := []string{"oauth", "api-key"}
	if !reflect.DeepEqual(res.AuthMethods, wantAuth) {
		t.Fatalf("AuthMethods = %v, want %v", res.AuthMethods, wantAuth)
	}
	if len(res.Modes) != 3 || res.Modes[0].ID != "default" || res.Modes[1].ID != "plan" || res.Modes[2].ID != "auto" {
		t.Fatalf("Modes = %+v, want default/plan/auto", res.Modes)
	}
	if len(res.Models) != 3 {
		t.Fatalf("len(Models) = %d (%+v), want 3 (default + 2 models)", len(res.Models), res.Models)
	}
	wantLevels := []string{"low", "medium", "high", "xhigh"}
	for _, m := range res.Models {
		if !reflect.DeepEqual(m.ReasoningLevels, wantLevels) {
			t.Fatalf("model %s ReasoningLevels = %v, want %v", m.ID, m.ReasoningLevels, wantLevels)
		}
		if m.DefaultReasoning != "low" {
			t.Fatalf("model %s DefaultReasoning = %q, want low", m.ID, m.DefaultReasoning)
		}
	}

	StopACPProvider("fake-acp-test")
}
