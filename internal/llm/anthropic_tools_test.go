package llm

import "testing"

// A schema that loses required tells the model every parameter is optional: it
// omits one, the validator rejects the call, and the turn goes on a retry.
func TestAnthropicInputSchemaKeepsRequired(t *testing.T) {
	schema := anthropicInputSchema(map[string]any{
		"type":       "object",
		"properties": map[string]any{"path": map[string]any{"type": "string"}},
		"required":   []any{"path"},
	})

	if len(schema.Required) != 1 || schema.Required[0] != "path" {
		t.Fatalf("required was dropped: %#v", schema.Required)
	}
	if schema.Properties == nil {
		t.Fatal("properties was dropped")
	}
}

// A schema that names nothing required must not gain one.
func TestAnthropicInputSchemaWithoutRequired(t *testing.T) {
	schema := anthropicInputSchema(map[string]any{"type": "object"})

	if len(schema.Required) != 0 {
		t.Fatalf("a schema with no required gained %#v", schema.Required)
	}
}
