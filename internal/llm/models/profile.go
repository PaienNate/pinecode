package models

import (
	"slices"
	"strings"
)

// EditStyle describes the file-editing mechanism a model family handles most
// reliably. It guides prompt instructions when the corresponding edit tool is
// present in the active tool loadout, without ever granting tools that the
// current role/face forbids.
type EditStyle string

const (
	// EditStyleDefault leaves editing instructions neutral (used for unknown or
	// custom model IDs so relay/test models keep baseline behavior).
	EditStyleDefault EditStyle = ""
	// EditStyleApplyPatch prefers V4A / unified diffs via apply_patch (e.g.
	// OpenAI GPT-5+, Codex, and o-series models trained on patch formats).
	EditStyleApplyPatch EditStyle = "apply_patch"
	// EditStyleEdit prefers exact string replacement via edit (e.g. Claude and
	// Gemini families).
	EditStyleEdit EditStyle = "edit"
	// EditStyleHashline prefers line-anchored hashline patches via edit's
	// `input` parameter (e.g. open-weights models and families where exact
	// multi-line whitespace reproduction is error-prone).
	EditStyleHashline EditStyle = "hashline"
)

// PromptTier controls system-prompt verbosity relative to the model's context
// window budget.
type PromptTier string

const (
	PromptTierStandard PromptTier = "standard"
	PromptTierCompact  PromptTier = "compact"
)

// PromptFamily selects the model-family-tuned prompt supplement distilled from
// battle-tested harness prompts (OpenCode / Codex / Gemini / open-weights).
type PromptFamily string

const (
	PromptFamilyDefault     PromptFamily = ""
	PromptFamilyOpenAI      PromptFamily = "openai"
	PromptFamilyAnthropic   PromptFamily = "anthropic"
	PromptFamilyGemini      PromptFamily = "gemini"
	PromptFamilyOpenWeights PromptFamily = "open_weights"
)

// CompactPromptMaxContext is the context window ceiling at or below which a
// model switches to PromptTierCompact to preserve working context.
const CompactPromptMaxContext = 65_536

// ModelProfile is the declarative runtime and prompting policy resolved for a
// model ID from models.dev metadata and family heuristics.
type ModelProfile struct {
	ModelID              string
	Family               string
	Known                bool
	OpenWeights          bool
	ContextWindow        int
	MaxOutputTokens      int
	EditStyle            EditStyle
	PromptTier           PromptTier
	PromptFamily         PromptFamily
	ToolsSupported       bool
	TemperatureSupported bool
	Multimodal           bool
	Reasoning            bool
	ReasoningEfforts     []string
	ReasoningToggle      bool
	InterleavedField     string
}

// ProfileFor resolves the declarative ModelProfile for modelID using the
// authoritative models.dev catalog first and falling back to family heuristics
// for unlisted variants. Unknown/custom model IDs receive safe, neutral
// defaults (EditStyleDefault, PromptTierStandard, ToolsSupported=true,
// TemperatureSupported=true).
func ProfileFor(modelID string) ModelProfile {
	spec, known := LookupSpec(modelID)
	baseID := normalizeBaseID(modelID)

	family := strings.ToLower(strings.TrimSpace(spec.Family))
	if family == "" {
		family = inferFamilyFromID(baseID)
	}

	contextWindow := spec.ContextWindow
	maxTokens := spec.MaxTokens
	multimodal := spec.Limits().Multimodal
	if !known {
		if est, ok := Estimate(modelID); ok {
			if contextWindow <= 0 {
				contextWindow = est.ContextWindow
			}
			if maxTokens <= 0 {
				maxTokens = est.MaxTokens
			}
			multimodal = multimodal || est.Multimodal
		}
	}

	toolsSupported := true
	if spec.ToolCall != nil {
		toolsSupported = *spec.ToolCall
	}
	temperatureSupported := true
	if spec.Temperature != nil {
		temperatureSupported = *spec.Temperature
	}

	return ModelProfile{
		ModelID:              strings.TrimSpace(modelID),
		Family:               family,
		Known:                known,
		OpenWeights:          spec.OpenWeights,
		ContextWindow:        contextWindow,
		MaxOutputTokens:      maxTokens,
		EditStyle:            resolveEditStyle(family, baseID, spec.OpenWeights),
		PromptTier:           resolvePromptTier(contextWindow),
		PromptFamily:         resolvePromptFamily(family, baseID, spec.OpenWeights),
		ToolsSupported:       toolsSupported,
		TemperatureSupported: temperatureSupported,
		Multimodal:           multimodal,
		Reasoning:            spec.Reasoning,
		ReasoningEfforts:     slices.Clone(spec.ReasoningEfforts),
		ReasoningToggle:      spec.ReasoningToggle,
		InterleavedField:     spec.InterleavedField,
	}
}

// WithContextWindow returns a copy of p with its ContextWindow and PromptTier
// recalculated against an effective runtime context window (e.g. a user pin or
// provider-reported window).
func (p ModelProfile) WithContextWindow(window int) ModelProfile {
	if window <= 0 {
		return p
	}
	p.ContextWindow = window
	p.PromptTier = resolvePromptTier(window)
	return p
}

// EffectiveEditStyle returns the edit style to use after honoring an explicit
// per-model toolset preference (ModelSettings.Toolset). Unrecognized or empty
// toolset values fall back to the profile's inferred EditStyle.
func (p ModelProfile) EffectiveEditStyle(toolset string) EditStyle {
	switch strings.ToLower(strings.TrimSpace(toolset)) {
	case "apply_patch", "apply-patch", "patch", "v4a", "codex":
		return EditStyleApplyPatch
	case "edit", "search_replace", "search-replace", "replace":
		return EditStyleEdit
	case "hashline", "hash":
		return EditStyleHashline
	default:
		return p.EditStyle
	}
}

func resolvePromptTier(contextWindow int) PromptTier {
	if contextWindow > 0 && contextWindow <= CompactPromptMaxContext {
		return PromptTierCompact
	}
	return PromptTierStandard
}

func resolvePromptFamily(family, baseID string, openWeights bool) PromptFamily {
	fam := strings.ToLower(strings.TrimSpace(family))
	id := strings.ToLower(strings.TrimSpace(baseID))

	if fam == "gpt-oss" || strings.HasPrefix(fam, "gpt-oss-") || strings.HasPrefix(id, "gpt-oss") {
		return PromptFamilyOpenWeights
	}
	if fam == "claude" || strings.HasPrefix(fam, "claude-") || strings.HasPrefix(id, "claude") {
		return PromptFamilyAnthropic
	}
	if fam == "gemini" || strings.HasPrefix(fam, "gemini-") || strings.HasPrefix(id, "gemini") {
		return PromptFamilyGemini
	}
	if isOpenAIPatchFamily(fam, id) || fam == "gpt" || strings.HasPrefix(fam, "gpt-") {
		return PromptFamilyOpenAI
	}
	if openWeights || isHashlineFamily(fam, id) {
		return PromptFamilyOpenWeights
	}
	return PromptFamilyDefault
}

func resolveEditStyle(family, baseID string, openWeights bool) EditStyle {
	fam := strings.ToLower(strings.TrimSpace(family))
	id := strings.ToLower(strings.TrimSpace(baseID))

	// Open-weights OpenAI models (gpt-oss) behave like open-weights models rather
	// than proprietary Codex/GPT-5 models trained on V4A apply_patch.
	if fam == "gpt-oss" || strings.HasPrefix(fam, "gpt-oss-") || strings.HasPrefix(id, "gpt-oss") {
		return EditStyleHashline
	}

	// OpenAI Codex, GPT-5+, GPT-6+, and o-series families prefer V4A/unified
	// patches via apply_patch.
	if isOpenAIPatchFamily(fam, id) {
		return EditStyleApplyPatch
	}

	// Anthropic Claude and Google Gemini families excel at exact search-replace.
	if isExactEditFamily(fam, id) {
		return EditStyleEdit
	}

	// Open-weights and major Chinese/open coding model families achieve higher
	// edit accuracy with line-anchored hashline patches.
	if openWeights || isHashlineFamily(fam, id) {
		return EditStyleHashline
	}

	// Legacy GPT-4 / GPT-3.5 (proprietary, not V4A-trained) prefer standard edit.
	if fam == "gpt" || strings.HasPrefix(fam, "gpt-") {
		return EditStyleEdit
	}

	return EditStyleDefault
}

func isOpenAIPatchFamily(fam, id string) bool {
	if strings.Contains(fam, "codex") || strings.Contains(id, "codex") {
		return true
	}
	if fam == "o" || strings.HasPrefix(fam, "o-") || isOSeriesID(id) {
		return true
	}
	switch fam {
	case "gpt-sol", "gpt-luna", "gpt-terra", "gpt-astra":
		return true
	}
	if strings.HasPrefix(id, "gpt-5") || strings.HasPrefix(id, "gpt-6") {
		return true
	}
	return false
}

func isExactEditFamily(fam, id string) bool {
	if fam == "claude" || strings.HasPrefix(fam, "claude-") || strings.HasPrefix(id, "claude") {
		return true
	}
	if fam == "gemini" || strings.HasPrefix(fam, "gemini-") || strings.HasPrefix(id, "gemini") {
		return true
	}
	return false
}

func isHashlineFamily(fam, id string) bool {
	prefixes := []string{
		"deepseek",
		"qwen",
		"glm",
		"kimi",
		"minimax",
		"llama",
		"mistral",
		"devstral",
		"codestral",
		"step",
		"mimo",
	}
	for _, p := range prefixes {
		if fam == p || strings.HasPrefix(fam, p+"-") || strings.HasPrefix(fam, p+"v") || strings.HasPrefix(id, p) {
			return true
		}
	}
	return false
}

func inferFamilyFromID(baseID string) string {
	id := strings.ToLower(strings.TrimSpace(baseID))
	switch {
	case id == "":
		return ""
	case strings.Contains(id, "codex"):
		return "gpt-codex"
	case strings.HasPrefix(id, "gpt-oss"):
		return "gpt-oss"
	case strings.HasPrefix(id, "gpt-"):
		return "gpt"
	case isOSeriesID(id):
		return "o"
	case strings.HasPrefix(id, "claude-opus"):
		return "claude-opus"
	case strings.HasPrefix(id, "claude-sonnet"):
		return "claude-sonnet"
	case strings.HasPrefix(id, "claude-haiku"):
		return "claude-haiku"
	case strings.HasPrefix(id, "claude"):
		return "claude"
	case strings.HasPrefix(id, "gemini"):
		return "gemini"
	case strings.HasPrefix(id, "deepseek"):
		return "deepseek"
	case strings.HasPrefix(id, "qwen"):
		return "qwen"
	case strings.HasPrefix(id, "glm"):
		return "glm"
	case strings.HasPrefix(id, "kimi"):
		return "kimi"
	case strings.HasPrefix(id, "minimax"):
		return "minimax"
	case strings.HasPrefix(id, "llama"):
		return "llama"
	case strings.HasPrefix(id, "mistral"), strings.HasPrefix(id, "devstral"), strings.HasPrefix(id, "codestral"):
		return "mistral"
	default:
		return ""
	}
}

func isOSeriesID(id string) bool {
	for _, prefix := range []string{"o1", "o3", "o4"} {
		if id == prefix || strings.HasPrefix(id, prefix+"-") {
			return true
		}
	}
	return false
}
