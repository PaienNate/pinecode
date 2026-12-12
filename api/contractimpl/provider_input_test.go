package contractimpl

import (
	"testing"

	"auth/internal/host/agentconfig"
	"auth/model"
)

// The mapping from a stored provider row onto the adapter's input is the last
// link in the chain: a setting that does not survive it never reaches the wire,
// however well the rest is tested. It lives in a function of its own so this can
// be checked without a live turn.

func TestProviderInputFromRowCarriesWireAPIAndHeaders(t *testing.T) {
	row := model.ProviderModel{
		Name:        "relay",
		Type:        "openai",
		APIKey:      "sk-test",
		BaseURL:     "http://127.0.0.1:1/v1",
		WireAPI:     "responses",
		HTTPHeaders: `{"x-openai-actor-authorization":"local-image-extension"}`,
	}

	got := providerInputFromRow(row, "gpt-5.5", agentconfig.ModelSettings{})

	if got.Type != "openai" || got.Model != "gpt-5.5" {
		t.Errorf("type/model = %q/%q, want openai/gpt-5.5", got.Type, got.Model)
	}
	if got.WireAPI != "responses" {
		t.Errorf("wireAPI = %q, want responses", got.WireAPI)
	}
	if got.HTTPHeaders["x-openai-actor-authorization"] != "local-image-extension" {
		t.Errorf("headers = %v, want the configured header", got.HTTPHeaders)
	}
	if got.APIKey != "sk-test" || got.BaseURL != "http://127.0.0.1:1/v1" {
		t.Errorf("key/base = %q/%q, want them carried through", got.APIKey, got.BaseURL)
	}
}

// TestProviderInputFromRowToleratesBrokenHeaders proves a column that does not
// parse costs the row its headers, never its turn.
func TestProviderInputFromRowToleratesBrokenHeaders(t *testing.T) {
	row := model.ProviderModel{Type: "openai", WireAPI: "responses", HTTPHeaders: "{not json"}

	got := providerInputFromRow(row, "gpt-5.5", agentconfig.ModelSettings{})

	if len(got.HTTPHeaders) != 0 {
		t.Errorf("headers = %v, want none", got.HTTPHeaders)
	}
	if got.WireAPI != "responses" {
		t.Errorf("wireAPI = %q, want responses kept", got.WireAPI)
	}
}

// TestProviderInputFromRowCarriesModelSettings closes the last gap between the
// settings screen and the wire: a model's stored reasoning level and token
// budget have to reach the adapter, or the reasoning block is never requested at
// all (effort stays empty, so no reasoning and no encrypted content).
func TestProviderInputFromRowCarriesModelSettings(t *testing.T) {
	row := model.ProviderModel{ID: "prv_1", Name: "relay", Type: "openai", WireAPI: "responses"}
	settings := agentconfig.ModelSettings{
		Model:            "prv_1/gpt-5.5",
		MaxTokens:        2048,
		Temperature:      0.3,
		ReasoningDefault: "high",
	}

	got := providerInputFromRow(row, "gpt-5.5", settings)

	if got.ReasoningEffort != "high" {
		t.Errorf("reasoning effort = %q, want high", got.ReasoningEffort)
	}
	if got.MaxTokens != 2048 {
		t.Errorf("max tokens = %d, want 2048", got.MaxTokens)
	}
	if got.Temperature != 0.3 || got.TemperatureSet {
		t.Errorf("temperature = %v (set %v), want 0.3 as configured (not per-request override next to reasoning)", got.Temperature, got.TemperatureSet)
	}
}

// TestProviderInputFromRowWithoutSettingsSendsNothing keeps a row the user never
// configured on the backend's own defaults.
func TestProviderInputFromRowWithoutSettingsSendsNothing(t *testing.T) {
	row := model.ProviderModel{ID: "prv_1", Name: "relay", Type: "openai"}

	got := providerInputFromRow(row, "gpt-5.5", agentconfig.ModelSettings{})

	if got.ReasoningEffort != "" {
		t.Errorf("reasoning effort = %q, want empty", got.ReasoningEffort)
	}
	if got.MaxTokens != 0 || got.TemperatureSet {
		t.Errorf("max tokens = %d, temperature set = %v, want the backend defaults", got.MaxTokens, got.TemperatureSet)
	}
}

// TestModelReference pins the key the settings are filed under: the same
// "<providerID>/<modelID>" the model list reports.
func TestModelReference(t *testing.T) {
	row := model.ProviderModel{ID: "prv_1"}
	if got := modelReference(row, "gpt-5.5"); got != "prv_1/gpt-5.5" {
		t.Errorf("reference = %q, want prv_1/gpt-5.5", got)
	}
}

func TestProviderInputFromRowCarriesAllProviderFields(t *testing.T) {
	t.Setenv("PINECODE_HOME", t.TempDir())

	kimiRow := model.ProviderModel{
		Name:         "kimi",
		Type:         "kimi",
		Mode:         "subscription",
		Region:       "china",
		KimiIdentity: "0123456789abcdef0123456789abcdef",
		APIKey:       "should-be-ignored-for-subscription",
		Proxy:        "none",
		TimeoutMS:    30000,
	}
	gotKimi := providerInputFromRow(kimiRow, "kimi-for-coding", agentconfig.ModelSettings{})
	if gotKimi.Mode != "subscription" || gotKimi.Region != "china" || gotKimi.KimiIdentity != kimiRow.KimiIdentity {
		t.Fatalf("unexpected kimi fields: %+v", gotKimi)
	}
	if gotKimi.APIKey != "" {
		t.Fatalf("kimi subscription should not resolve APIKey, got %q", gotKimi.APIKey)
	}
	if gotKimi.AuthPath == "" {
		t.Fatal("kimi AuthPath should be populated from KimiIdentity")
	}
	if gotKimi.ProxyURL != "none" || gotKimi.Timeout.Milliseconds() != 30000 {
		t.Fatalf("unexpected proxy/timeout: %q / %v", gotKimi.ProxyURL, gotKimi.Timeout)
	}

	acpRow := model.ProviderModel{
		Name:      "claude-acp",
		Type:      "acp",
		ACPConfig: `{"command":"claude-agent-acp","args":["--stdio"],"permissions":"allow","process":"per_session"}`,
	}
	gotACP := providerInputFromRow(acpRow, "default", agentconfig.ModelSettings{})
	if gotACP.ACP == nil || gotACP.ACP.Command != "claude-agent-acp" || gotACP.ACP.Permissions != "allow" {
		t.Fatalf("unexpected acp config: %+v", gotACP.ACP)
	}
}
