package llm

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestListModelsFiltersBySupportedEndpoints(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"object": "list",
			"data": [
				{"id": "claude-opus-5-5", "name": "Claude Opus 5.5", "context_length": 1000000, "supported_endpoints": ["/messages"]},
				{"id": "gpt-6.3-astra", "name": "GPT-6.3 Astra", "context_length": 1050000, "supported_endpoints": ["/chat/completions", "/responses"]},
				{"id": "deepseek/deepseek-v4.1-flash", "name": "DeepSeek V4.1 Flash", "context_length": 1000000, "supported_endpoints": ["/chat/completions", "/responses", "/messages"]},
				{"id": "plain-model", "name": "Plain Model", "context_length": 128000}
			]
		}`))
	}))
	defer srv.Close()

	openaiModels, err := ListModels(context.Background(), ProviderInput{
		Type:    "openai",
		BaseURL: srv.URL + "/provider/v1",
		APIKey:  "test-key",
	})
	if err != nil {
		t.Fatalf("ListModels openai: %v", err)
	}
	if len(openaiModels) != 3 {
		t.Fatalf("openai got %d models (%+v), want 3 (excluding /messages-only Claude)", len(openaiModels), openaiModels)
	}
	for _, m := range openaiModels {
		if m.ID == "claude-opus-5-5" {
			t.Fatalf("openai listing must exclude /messages-only model %q", m.ID)
		}
	}

	anthropicModels, err := ListModels(context.Background(), ProviderInput{
		Type:    "anthropic",
		BaseURL: srv.URL + "/provider/v1",
		APIKey:  "test-key",
	})
	if err != nil {
		t.Fatalf("ListModels anthropic: %v", err)
	}
	if len(anthropicModels) != 3 {
		t.Fatalf("anthropic got %d models (%+v), want 3 (Claude + DeepSeek + plain)", len(anthropicModels), anthropicModels)
	}
	for _, m := range anthropicModels {
		if m.ID == "gpt-6.3-astra" {
			t.Fatalf("anthropic listing must exclude openai-only model %q", m.ID)
		}
	}
}
