package prompts

import (
	"strings"
	"testing"

	"auth/internal/llm/models"
)

func TestFamilyPrompt_AllEmbedded(t *testing.T) {
	families := []models.PromptFamily{
		models.PromptFamilyOpenAI,
		models.PromptFamilyAnthropic,
		models.PromptFamilyGemini,
		models.PromptFamilyOpenWeights,
	}
	for _, fam := range families {
		if body := FamilyPrompt(fam); body == "" {
			t.Fatalf("FamilyPrompt(%q) returned empty string", fam)
		}
	}
	if body := FamilyPrompt(models.PromptFamilyDefault); body != "" {
		t.Fatalf("FamilyPrompt(default) = %q, want empty", body)
	}
}

func TestProfileGuidance_FamiliesAndToolSurface(t *testing.T) {
	fullTools := []string{"read", "write", "edit", "apply_patch", "shell", "todo_write"}
	readOnlyTools := []string{"read", "grep", "glob", "shell"}

	t.Run("openai codex injects family block and apply_patch guidance", func(t *testing.T) {
		p := models.ProfileFor("gpt-5.3-codex")
		got := ProfileGuidance(p, p.EditStyle, fullTools, false)
		if !strings.Contains(got, "# Completing the user's task") {
			t.Fatalf("expected openai family guidance, got %q", got)
		}
		if !strings.Contains(got, "<tool_guidance>") || !strings.Contains(got, "`apply_patch`") {
			t.Fatalf("expected apply_patch tool guidance, got %q", got)
		}
		if strings.Contains(got, "<context_budget>") {
			t.Fatalf("standard tier should not include context_budget, got %q", got)
		}
	})

	t.Run("anthropic claude injects lean comment guidance and exact edit", func(t *testing.T) {
		p := models.ProfileFor("claude-sonnet-4-6")
		got := ProfileGuidance(p, p.EditStyle, fullTools, false)
		if !strings.Contains(got, "# Code comments") {
			t.Fatalf("expected anthropic family guidance, got %q", got)
		}
		if !strings.Contains(got, "`oldString`/`newString`") {
			t.Fatalf("expected exact edit guidance, got %q", got)
		}
	})

	t.Run("gemini injects convention workflow and exact edit", func(t *testing.T) {
		p := models.ProfileFor("gemini-2.5-pro")
		got := ProfileGuidance(p, p.EditStyle, fullTools, false)
		if !strings.Contains(got, "Understand -> Plan -> Implement -> Verify") {
			t.Fatalf("expected gemini family guidance, got %q", got)
		}
		if !strings.Contains(got, "`oldString`/`newString`") {
			t.Fatalf("expected exact edit guidance, got %q", got)
		}
	})

	t.Run("open weights injects truthfulness guidance and hashline edit", func(t *testing.T) {
		p := models.ProfileFor("deepseek-v4-flash")
		got := ProfileGuidance(p, p.EditStyle, fullTools, false)
		if !strings.Contains(got, "Evidence before synthesis") {
			t.Fatalf("expected open_weights family guidance, got %q", got)
		}
		if !strings.Contains(got, "hashline") {
			t.Fatalf("expected hashline guidance, got %q", got)
		}
	})

	t.Run("read-only surface never mentions edit, write, or apply_patch", func(t *testing.T) {
		p := models.ProfileFor("gpt-5.3-codex")
		got := ProfileGuidance(p, p.EditStyle, readOnlyTools, false)
		for _, forbidden := range []string{"`edit`", "`write`", "`apply_patch`"} {
			if strings.Contains(got, forbidden) {
				t.Fatalf("read-only surface should not mention %s, got %q", forbidden, got)
			}
		}
		if !strings.Contains(got, "`read` instead of `cat`") {
			t.Fatalf("read-only surface with read+shell should still guide shell vs read, got %q", got)
		}
	})

	t.Run("empty tool list emits no tool_guidance", func(t *testing.T) {
		p := models.ProfileFor("gpt-5.3-codex")
		got := ProfileGuidance(p, p.EditStyle, nil, false)
		if strings.Contains(got, "<tool_guidance>") {
			t.Fatalf("empty tool surface should not include tool_guidance, got %q", got)
		}
	})

	t.Run("custom base override suppresses family prose while keeping tool guidance", func(t *testing.T) {
		p := models.ProfileFor("gpt-5.3-codex")
		got := ProfileGuidance(p, p.EditStyle, fullTools, true)
		if strings.Contains(got, "# Completing the user's task") {
			t.Fatalf("custom base override should suppress family prompt block, got %q", got)
		}
		if !strings.Contains(got, "`apply_patch`") {
			t.Fatalf("custom base override should still keep tool guidance, got %q", got)
		}
	})

	t.Run("apply_patch falls back to edit when apply_patch tool absent", func(t *testing.T) {
		p := models.ProfileFor("gpt-5.3-codex")
		got := ProfileGuidance(p, p.EditStyle, []string{"read", "edit"}, false)
		if strings.Contains(got, "`apply_patch`") || !strings.Contains(got, "`edit`") {
			t.Fatalf("expected fallback to edit guidance, got %q", got)
		}
	})

	t.Run("compact tier emits context_budget and omits todo_write line", func(t *testing.T) {
		p := models.ProfileFor("ollama/qwen3-8b-32k")
		got := ProfileGuidance(p, p.EditStyle, fullTools, false)
		if !strings.Contains(got, "<context_budget>") {
			t.Fatalf("expected context_budget for compact tier, got %q", got)
		}
		if !strings.Contains(got, "hashline") {
			t.Fatalf("expected hashline strategy for qwen, got %q", got)
		}
		if strings.Contains(got, "todo_write") {
			t.Fatalf("compact tier should omit todo_write guidance, got %q", got)
		}
	})

	t.Run("unknown model emits no family prompt on empty tools", func(t *testing.T) {
		p := models.ProfileFor("fixture-model")
		got := ProfileGuidance(p, p.EditStyle, nil, false)
		if got != "" {
			t.Fatalf("expected empty guidance for unknown model with no tools, got %q", got)
		}
	})
}
