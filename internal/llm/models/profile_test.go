package models

import (
	"slices"
	"testing"
)

func TestProfileFor_EditStyleAndFamily(t *testing.T) {
	tests := []struct {
		name       string
		modelID    string
		wantStyle  EditStyle
		wantTier   PromptTier
		wantFamily PromptFamily
	}{
		{
			name:       "gpt-5 uses apply_patch",
			modelID:    "gpt-5",
			wantStyle:  EditStyleApplyPatch,
			wantTier:   PromptTierStandard,
			wantFamily: PromptFamilyOpenAI,
		},
		{
			name:       "gpt-5.3-codex uses apply_patch",
			modelID:    "gpt-5.3-codex",
			wantStyle:  EditStyleApplyPatch,
			wantTier:   PromptTierStandard,
			wantFamily: PromptFamilyOpenAI,
		},
		{
			name:       "o3 uses apply_patch",
			modelID:    "o3",
			wantStyle:  EditStyleApplyPatch,
			wantTier:   PromptTierStandard,
			wantFamily: PromptFamilyOpenAI,
		},
		{
			name:       "gpt-4o uses exact edit",
			modelID:    "gpt-4o",
			wantStyle:  EditStyleEdit,
			wantTier:   PromptTierStandard,
			wantFamily: PromptFamilyOpenAI,
		},
		{
			name:       "gpt-oss uses hashline",
			modelID:    "gpt-oss-120b",
			wantStyle:  EditStyleHashline,
			wantTier:   PromptTierCompact,
			wantFamily: PromptFamilyOpenWeights,
		},
		{
			name:       "claude sonnet uses exact edit",
			modelID:    "claude-sonnet-4-6",
			wantStyle:  EditStyleEdit,
			wantTier:   PromptTierStandard,
			wantFamily: PromptFamilyAnthropic,
		},
		{
			name:       "gemini pro uses exact edit",
			modelID:    "gemini-2.5-pro",
			wantStyle:  EditStyleEdit,
			wantTier:   PromptTierStandard,
			wantFamily: PromptFamilyGemini,
		},
		{
			name:       "deepseek uses hashline",
			modelID:    "deepseek-v4-flash",
			wantStyle:  EditStyleHashline,
			wantTier:   PromptTierStandard,
			wantFamily: PromptFamilyOpenWeights,
		},
		{
			name:       "qwen uses hashline",
			modelID:    "qwen3-coder-480b",
			wantStyle:  EditStyleHashline,
			wantTier:   PromptTierStandard,
			wantFamily: PromptFamilyOpenWeights,
		},
		{
			name:       "glm uses hashline",
			modelID:    "glm-5.3",
			wantStyle:  EditStyleHashline,
			wantTier:   PromptTierStandard,
			wantFamily: PromptFamilyOpenWeights,
		},
		{
			name:       "kimi uses hashline",
			modelID:    "kimi-k2.5",
			wantStyle:  EditStyleHashline,
			wantTier:   PromptTierStandard,
			wantFamily: PromptFamilyOpenWeights,
		},
		{
			name:       "small context suffix triggers compact tier",
			modelID:    "ollama/qwen3-8b-32k",
			wantStyle:  EditStyleHashline,
			wantTier:   PromptTierCompact,
			wantFamily: PromptFamilyOpenWeights,
		},
		{
			name:       "unknown model stays neutral default",
			modelID:    "fixture-model",
			wantStyle:  EditStyleDefault,
			wantTier:   PromptTierStandard,
			wantFamily: PromptFamilyDefault,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p := ProfileFor(tc.modelID)
			if p.EditStyle != tc.wantStyle {
				t.Fatalf("ProfileFor(%q).EditStyle = %q, want %q (family=%q openWeights=%v)", tc.modelID, p.EditStyle, tc.wantStyle, p.Family, p.OpenWeights)
			}
			if p.PromptTier != tc.wantTier {
				t.Fatalf("ProfileFor(%q).PromptTier = %q, want %q (ctx=%d)", tc.modelID, p.PromptTier, tc.wantTier, p.ContextWindow)
			}
			if p.PromptFamily != tc.wantFamily {
				t.Fatalf("ProfileFor(%q).PromptFamily = %q, want %q", tc.modelID, p.PromptFamily, tc.wantFamily)
			}
		})
	}
}

func TestProfileFor_CapabilitiesAndOverrides(t *testing.T) {
	resetStoreForTest(t)

	raw := `{
		"custom": {
			"models": {
				"strict-small-model": {
					"id": "strict-small-model",
					"family": "custom-open",
					"open_weights": true,
					"tool_call": false,
					"temperature": false,
					"reasoning": true,
					"reasoning_options": [
						{"type": "effort", "values": ["low", "high"]},
						{"type": "toggle"}
					],
					"interleaved": {"field": "reasoning_content"},
					"limit": {"context": 32768, "output": 4096}
				}
			}
		}
	}`
	if _, err := Import([]byte(raw), "merge"); err != nil {
		t.Fatalf("Import: %v", err)
	}

	p := ProfileFor("strict-small-model")
	if !p.Known {
		t.Fatal("expected Known=true")
	}
	if p.ToolsSupported {
		t.Fatal("expected ToolsSupported=false")
	}
	if p.TemperatureSupported {
		t.Fatal("expected TemperatureSupported=false")
	}
	if p.MaxOutputTokens != 4_096 {
		t.Fatalf("MaxOutputTokens = %d, want 4096", p.MaxOutputTokens)
	}
	if p.PromptTier != PromptTierCompact {
		t.Fatalf("PromptTier = %q, want compact", p.PromptTier)
	}
	if p.EditStyle != EditStyleHashline {
		t.Fatalf("EditStyle = %q, want hashline for openWeights", p.EditStyle)
	}
	if !slices.Equal(p.ReasoningEfforts, []string{"low", "high"}) {
		t.Fatalf("ReasoningEfforts = %v, want [low high]", p.ReasoningEfforts)
	}
	if p.InterleavedField != "reasoning_content" {
		t.Fatalf("InterleavedField = %q, want reasoning_content", p.InterleavedField)
	}

	// Explicit toolset overrides take precedence over inferred edit style.
	if got := p.EffectiveEditStyle("apply_patch"); got != EditStyleApplyPatch {
		t.Fatalf("EffectiveEditStyle(apply_patch) = %q, want apply_patch", got)
	}
	if got := p.EffectiveEditStyle("edit"); got != EditStyleEdit {
		t.Fatalf("EffectiveEditStyle(edit) = %q, want edit", got)
	}
	if got := p.EffectiveEditStyle("unknown-preset"); got != EditStyleHashline {
		t.Fatalf("EffectiveEditStyle(unknown) = %q, want fallback hashline", got)
	}

	// WithContextWindow updates PromptTier dynamically when a user/provider pins a window.
	expanded := p.WithContextWindow(128_000)
	if expanded.PromptTier != PromptTierStandard {
		t.Fatalf("WithContextWindow(128000).PromptTier = %q, want standard", expanded.PromptTier)
	}
	shrunk := expanded.WithContextWindow(32_000)
	if shrunk.PromptTier != PromptTierCompact {
		t.Fatalf("WithContextWindow(32000).PromptTier = %q, want compact", shrunk.PromptTier)
	}
}
