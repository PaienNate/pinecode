package llm

import (
	"strings"
	"testing"
)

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

func TestAnthropicSplitMessagesConcatenatesSystemMessages(t *testing.T) {
	p := &anthropicProvider{model: "claude-sonnet-4-5"}
	system, _, err := p.splitMessages([]Message{
		{Role: RoleSystem, Content: "Base system prompt"},
		{Role: RoleUser, Content: "hello"},
		{Role: RoleSystem, Content: "<system-reminder>Plan mode active</system-reminder>"},
	})
	if err != nil {
		t.Fatalf("splitMessages: %v", err)
	}
	if !strings.Contains(system, "Base system prompt") || !strings.Contains(system, "Plan mode active") {
		t.Fatalf("splitMessages overwrote base system prompt: %q", system)
	}
}

func TestAnthropicThinkingBudgetSupportsXHighAndMax(t *testing.T) {
	for _, level := range []string{"xhigh", "max"} {
		if budget := anthropicThinkingBudget(level, 16384); budget <= 0 {
			t.Fatalf("anthropicThinkingBudget(%q) = %d, want > 0", level, budget)
		}
	}
}
