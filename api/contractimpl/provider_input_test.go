package contractimpl

import (
	"testing"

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

	got := providerInputFromRow(row, "gpt-5.5")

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

	got := providerInputFromRow(row, "gpt-5.5")

	if len(got.HTTPHeaders) != 0 {
		t.Errorf("headers = %v, want none", got.HTTPHeaders)
	}
	if got.WireAPI != "responses" {
		t.Errorf("wireAPI = %q, want responses kept", got.WireAPI)
	}
}
