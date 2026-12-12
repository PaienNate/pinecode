package config

import (
	"strings"
	"testing"

	"auth/internal/llm/clientpreset"
)

// TestClientPresetValidation pins the two ways the key can be wrong: a typo in
// the id, and a preset on a row that never reads it.
func TestClientPresetValidation(t *testing.T) {
	valid := ProviderConfig{Name: "openai", Type: "openai", ClientPreset: "codex-cli"}
	valid.Normalize()
	if err := valid.Validate(); err != nil {
		t.Fatalf("a known preset on an openai row was refused: %v", err)
	}

	deepseek := ProviderConfig{Name: "deepseek", Type: "deepseek", ClientPreset: "workbuddy"}
	deepseek.Normalize()
	if err := deepseek.Validate(); err != nil {
		t.Fatalf("a known preset on a deepseek row was refused: %v", err)
	}

	unknown := ProviderConfig{Name: "openai", Type: "openai", ClientPreset: "no-such-client"}
	unknown.Normalize()
	err := unknown.Validate()
	if err == nil || !strings.Contains(err.Error(), "unknown client_preset") {
		t.Fatalf("unknown preset: err = %v, want an unknown client_preset error", err)
	}

	wrongType := ProviderConfig{Name: "codex", Type: "codex", ClientPreset: "codex-cli"}
	wrongType.Normalize()
	err = wrongType.Validate()
	if err == nil || !strings.Contains(err.Error(), "only allowed for openai and deepseek") {
		t.Fatalf("preset on codex: err = %v, want a type error", err)
	}
}

// TestClientPresetNormalizeTrims keeps a padded YAML value working.
func TestClientPresetNormalizeTrims(t *testing.T) {
	p := ProviderConfig{Name: "openai", Type: "openai", ClientPreset: "  codebuddy  "}
	p.Normalize()
	if p.ClientPreset != "codebuddy" {
		t.Fatalf("ClientPreset = %q, want the trimmed id", p.ClientPreset)
	}
	if err := p.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
}

// TestEveryCatalogueIDValidates keeps the schema description and the catalogue
// from drifting: an id the UI offers must be an id config accepts.
func TestEveryCatalogueIDValidates(t *testing.T) {
	ids := clientpreset.IDs()
	if len(ids) == 0 {
		t.Fatal("the catalogue is empty")
	}
	for _, id := range ids {
		p := ProviderConfig{Name: "openai", Type: "openai", ClientPreset: id}
		p.Normalize()
		if err := p.Validate(); err != nil {
			t.Errorf("catalogue id %q was refused by config: %v", id, err)
		}
	}
}
