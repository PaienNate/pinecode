package models

import (
	"regexp"
	"strconv"
	"strings"
)

// MatchKind describes how a model ID was matched against the catalog.
type MatchKind string

const (
	MatchNone        MatchKind = ""
	MatchExact       MatchKind = "exact"
	MatchExplicitTag MatchKind = "explicit_tag"
	MatchNormalized  MatchKind = "normalized"
	MatchHeuristic   MatchKind = "heuristic"
)

var (
	// bracketedWindowRe matches explicit bracketed context tags such as
	// "claude-sonnet-4-5[1m]" or "model[200k]".
	bracketedWindowRe = regexp.MustCompile(`(?i)\[(\d+(?:\.\d+)?)\s*(k|m)\]\s*$`)

	// suffixWindowRe matches trailing explicit capacity tags such as
	// "qwen-256k", "model-1m", "model:200k", "model_128k".
	suffixWindowRe = regexp.MustCompile(`(?i)[-_:@/](\d+(?:\.\d+)?)(k|m)$`)

	// dateSuffixRe strips trailing YYYYMMDD or YYYY-MM-DD release stamps.
	dateSuffixRe = regexp.MustCompile(`(?:[-_]\d{8}|[-_]\d{4}-\d{2}-\d{2})$`)

	// digitDotDigitRe / digitDashDigitRe convert version separators between
	// dots and hyphens (e.g. "claude-opus-5.5" <-> "claude-opus-5-5").
	digitDotDigitRe  = regexp.MustCompile(`(\d)\.(\d)`)
	digitDashDigitRe = regexp.MustCompile(`(\d)-(\d)`)
)

// variantSuffixes are relay/router/effort tags commonly appended to canonical
// model IDs by gateways, proxies, or ACP agents. Ordered longest-first so
// multi-segment suffixes are stripped cleanly.
var variantSuffixes = []string{
	":free",
	":thinking",
	":extended",
	":exacto",
	":nitro",
	":floor",
	":online",
	"-uncensored",
	"-experimental",
	"-contributor",
	"-reasoning",
	"-thinking",
	"-instruct",
	"-preview",
	"-minimal",
	"-latest",
	"-online",
	"-medium",
	"-xhigh",
	"-high",
	"-free",
	"-chat",
	"-low",
	"-exp",
	"-it",
}

// LookupSpec returns the full models.dev specification of a model using the
// authoritative catalog (runtime synced/imported overlay + embedded models.dev
// snapshot), with explicit capacity tag parsing and smart ID normalization.
//
// It does NOT apply family heuristics; callers that want heuristic fallback
// with an "estimated" marker should call Estimate when LookupSpec returns false.
func LookupSpec(id string) (ModelSpec, bool) {
	spec, kind, ok := resolveSpecInTable(id, lookupMergedSpec)
	if !ok || kind == MatchHeuristic {
		return ModelSpec{}, false
	}
	return spec, true
}

// Lookup returns the compact limits of a model using LookupSpec.
func Lookup(id string) (Limits, bool) {
	spec, ok := LookupSpec(id)
	if !ok {
		return Limits{}, false
	}
	return spec.Limits(), true
}

// LookupPrice reads the merged catalog's list price with the same smart ID
// normalization as LookupSpec, without any network access.
func LookupPrice(id string) (Price, bool) {
	spec, ok := LookupSpec(id)
	if !ok || spec.Price == nil {
		return Price{}, false
	}
	return *spec.Price, true
}

// Estimate returns a best-effort family heuristic context window for modern
// models that neither the provider nor the catalog knew by ID. Callers should
// treat the result as estimated.
func Estimate(id string) (Limits, bool) {
	s := normalizeBaseID(id)
	if s == "" {
		return Limits{}, false
	}
	// If the ID carries an explicit context suffix like "-256k" or "[1m]",
	// honor it even in Estimate.
	if w, _ := parseBracketedWindow(id); w > 0 {
		return Limits{ContextWindow: w}, true
	}
	if w := parseSuffixWindow(s); w > 0 {
		return Limits{ContextWindow: w}, true
	}
	return matchFamilyHeuristic(s)
}

func resolveSpecInTable(rawID string, lookup func(string) (ModelSpec, bool)) (ModelSpec, MatchKind, bool) {
	id := strings.TrimSpace(rawID)
	if id == "" {
		return ModelSpec{}, MatchNone, false
	}

	// 1. Explicit bracketed override like "claude-sonnet-4-5[1m]".
	if w, base := parseBracketedWindow(id); w > 0 {
		out := ModelSpec{ID: id, ContextWindow: w}
		if baseSpec, _, ok := resolveNormalizedSpec(base, lookup); ok {
			out = baseSpec
			out.ContextWindow = w
		}
		return out, MatchExplicitTag, true
	}

	// 2. Exact match (if a non-official gateway entry matched, check whether a
	// normalized first-party vendor entry exists so official specs take precedence).
	if v, ok := lookup(id); ok {
		if v.official {
			return v, MatchExact, true
		}
		if officialSpec, ok := resolveOfficialNormalizedSpec(id, lookup); ok {
			return officialSpec, MatchNormalized, true
		}
		return v, MatchExact, true
	}

	// 3. Normalized match against the catalog.
	if spec, ok := resolveNormalizedSpecEntry(id, lookup); ok {
		return spec, MatchNormalized, true
	}

	// 4. Trailing explicit capacity tag (e.g. "my-model-256k", "custom-1m").
	if w := parseSuffixWindow(strings.ToLower(id)); w > 0 {
		return ModelSpec{ID: id, ContextWindow: w}, MatchExplicitTag, true
	}

	return ModelSpec{}, MatchNone, false
}

func resolveNormalizedSpec(id string, lookup func(string) (ModelSpec, bool)) (ModelSpec, MatchKind, bool) {
	id = strings.TrimSpace(id)
	if id == "" {
		return ModelSpec{}, MatchNone, false
	}
	if v, ok := lookup(id); ok {
		if v.official {
			return v, MatchExact, true
		}
		if officialSpec, ok := resolveOfficialNormalizedSpec(id, lookup); ok {
			return officialSpec, MatchNormalized, true
		}
		return v, MatchExact, true
	}
	if spec, ok := resolveNormalizedSpecEntry(id, lookup); ok {
		return spec, MatchNormalized, true
	}
	return ModelSpec{}, MatchNone, false
}

func resolveOfficialNormalizedSpec(id string, lookup func(string) (ModelSpec, bool)) (ModelSpec, bool) {
	for _, cand := range normalizedCandidates(id) {
		if v, ok := lookup(cand); ok && v.official {
			return v, true
		}
	}
	return ModelSpec{}, false
}

func resolveNormalizedSpecEntry(id string, lookup func(string) (ModelSpec, bool)) (ModelSpec, bool) {
	var first ModelSpec
	var hasFirst bool
	for _, cand := range normalizedCandidates(id) {
		if v, ok := lookup(cand); ok {
			if v.official {
				return v, true
			}
			if !hasFirst {
				first = v
				hasFirst = true
			}
		}
	}
	return first, hasFirst
}

// normalizedCandidates produces progressively normalized lookup keys for a
// model ID: lowercase, vendor-prefix stripped, version dot/hyphen swapped, and
// relay/date/effort suffixes iteratively peeled off.
func normalizedCandidates(rawID string) []string {
	s := strings.TrimSpace(rawID)
	if s == "" {
		return nil
	}
	seen := make(map[string]struct{}, 16)
	out := make([]string, 0, 16)
	add := func(k string) {
		k = strings.TrimSpace(k)
		if k == "" {
			return
		}
		if _, dup := seen[k]; dup {
			return
		}
		seen[k] = struct{}{}
		out = append(out, k)
	}
	addWithVersionSwaps := func(k string) {
		add(k)
		if swapped := swapDotsToDashes(k); swapped != k {
			add(swapped)
		}
		if swapped := swapDashesToDots(k); swapped != k {
			add(swapped)
		}
	}

	lower := strings.ToLower(s)
	addWithVersionSwaps(lower)

	// Strip vendor/router prefix (e.g. "anthropic/claude-opus-4-6" -> "claude-opus-4-6",
	// "openrouter/google/gemini-3.1-pro" -> "gemini-3.1-pro").
	base := lower
	if idx := strings.LastIndex(base, "/"); idx >= 0 && idx < len(base)-1 {
		base = base[idx+1:]
		addWithVersionSwaps(base)
	}

	// Iteratively peel off trailing date stamps and relay/effort tags.
	cur := base
	for range 4 {
		next := stripOneTrailingTag(cur)
		if next == cur || next == "" {
			break
		}
		cur = next
		addWithVersionSwaps(cur)
	}

	return out
}

func normalizeBaseID(rawID string) string {
	s := strings.ToLower(strings.TrimSpace(rawID))
	if s == "" {
		return ""
	}
	if _, base := parseBracketedWindow(s); base != "" {
		s = strings.TrimSpace(base)
	}
	if idx := strings.LastIndex(s, "/"); idx >= 0 && idx < len(s)-1 {
		s = s[idx+1:]
	}
	return s
}

func stripOneTrailingTag(s string) string {
	if stripped := dateSuffixRe.ReplaceAllString(s, ""); stripped != s && stripped != "" {
		return stripped
	}
	for _, suf := range variantSuffixes {
		if strings.HasSuffix(s, suf) && len(s) > len(suf) {
			return s[:len(s)-len(suf)]
		}
	}
	return s
}

func swapDotsToDashes(s string) string {
	for {
		next := digitDotDigitRe.ReplaceAllString(s, "$1-$2")
		if next == s {
			return s
		}
		s = next
	}
}

func swapDashesToDots(s string) string {
	for {
		next := digitDashDigitRe.ReplaceAllString(s, "$1.$2")
		if next == s {
			return s
		}
		s = next
	}
}

func parseBracketedWindow(id string) (window int, base string) {
	m := bracketedWindowRe.FindStringSubmatchIndex(id)
	if m == nil {
		return 0, ""
	}
	w := scaleTokenSpec(id[m[2]:m[3]], id[m[4]:m[5]])
	if w <= 0 {
		return 0, ""
	}
	return w, strings.TrimSpace(id[:m[0]])
}

func parseSuffixWindow(lowerID string) int {
	m := suffixWindowRe.FindStringSubmatch(lowerID)
	if len(m) != 3 {
		return 0
	}
	return scaleTokenSpec(m[1], m[2])
}

func scaleTokenSpec(numStr, unit string) int {
	val, err := strconv.ParseFloat(numStr, 64)
	if err != nil || val <= 0 {
		return 0
	}
	var tokens float64
	switch strings.ToLower(unit) {
	case "k":
		tokens = val * 1000
	case "m":
		tokens = val * 1_000_000
	default:
		return 0
	}
	n := int(tokens)
	// Reject implausible values (e.g. "-7b" wouldn't match k/m, and "-1k" or
	// "-100m" are almost certainly model version tags, not context windows).
	if n < 8_000 || n > 10_000_000 {
		return 0
	}
	return n
}

// matchFamilyHeuristic infers a sensible context window for recognizable model
// families whose exact variant ID is not yet in models.dev (for example brand
// new ACP/preview models such as gemini-4-neon or hy4-flash-free).
func matchFamilyHeuristic(id string) (Limits, bool) {
	// Normalize version dots to dashes for prefix checks so "claude-opus-5.5"
	// and "claude-opus-5-5" follow one rule.
	d := swapDotsToDashes(id)

	switch {
	// Google Gemini & Antigravity Gemini Orchestrator models
	case strings.HasPrefix(d, "gemini-1-5-pro"):
		return Limits{ContextWindow: 2_097_152, MaxTokens: 8_192, Multimodal: true}, true
	case strings.HasPrefix(d, "gemini-1-5-flash"),
		strings.HasPrefix(d, "gemini-2-"),
		strings.HasPrefix(d, "gemini-3-"),
		strings.HasPrefix(d, "gemini-4-"),
		strings.HasPrefix(d, "gemini-pro-orchestrator"):
		return Limits{ContextWindow: 1_048_576, MaxTokens: 65_536, Multimodal: true}, true

	// Anthropic Claude 4.6+ / 5.x (1M) vs 3.5/3.7/4.0-4.5 (200K)
	case strings.HasPrefix(d, "claude-opus-5"),
		strings.HasPrefix(d, "claude-sonnet-5"),
		strings.HasPrefix(d, "claude-haiku-5"),
		strings.HasPrefix(d, "claude-fable-5"),
		strings.HasPrefix(d, "claude-opus-4-6"),
		strings.HasPrefix(d, "claude-opus-4-7"),
		strings.HasPrefix(d, "claude-opus-4-8"),
		strings.HasPrefix(d, "claude-opus-4-9"),
		strings.HasPrefix(d, "claude-sonnet-4-6"),
		strings.HasPrefix(d, "claude-sonnet-4-7"),
		strings.HasPrefix(d, "claude-sonnet-4-8"),
		strings.HasPrefix(d, "claude-sonnet-4-9"):
		return Limits{ContextWindow: 1_000_000, MaxTokens: 128_000, Multimodal: true}, true
	case strings.HasPrefix(d, "claude-3-5"),
		strings.HasPrefix(d, "claude-3-7"),
		strings.HasPrefix(d, "claude-opus-4"),
		strings.HasPrefix(d, "claude-sonnet-4"),
		strings.HasPrefix(d, "claude-haiku-4"):
		return Limits{ContextWindow: 200_000, MaxTokens: 64_000, Multimodal: true}, true

	// OpenAI GPT-6 / GPT-5.4+ / GPT-4.1 / GPT-5 / o-series
	case strings.HasPrefix(d, "gpt-6"),
		strings.HasPrefix(d, "gpt-5-4"),
		strings.HasPrefix(d, "gpt-5-5"),
		strings.HasPrefix(d, "gpt-5-6"):
		return Limits{ContextWindow: 922_000, MaxTokens: 128_000, Multimodal: true}, true
	case strings.HasPrefix(d, "gpt-4-1"):
		return Limits{ContextWindow: 1_047_576, MaxTokens: 32_768, Multimodal: true}, true
	case strings.HasPrefix(d, "gpt-5"):
		return Limits{ContextWindow: 272_000, MaxTokens: 128_000, Multimodal: true}, true
	case strings.HasPrefix(d, "o1"), strings.HasPrefix(d, "o3"), strings.HasPrefix(d, "o4"):
		return Limits{ContextWindow: 200_000, MaxTokens: 40_000, Multimodal: true}, true
	case strings.HasPrefix(d, "gpt-4o"), strings.HasPrefix(d, "gpt-4-turbo"):
		return Limits{ContextWindow: 128_000, MaxTokens: 16_384, Multimodal: true}, true

	// DeepSeek
	case strings.HasPrefix(d, "deepseek-v4-flash"), strings.HasPrefix(d, "deepseek-v4-1-flash"), strings.HasPrefix(d, "deepseek-flash"):
		return Limits{ContextWindow: 1_000_000, MaxTokens: 65_536, Multimodal: true}, true
	case strings.HasPrefix(d, "deepseek-v4"):
		return Limits{ContextWindow: 1_000_000, MaxTokens: 65_536}, true
	case strings.HasPrefix(d, "deepseek-v3"), strings.HasPrefix(d, "deepseek-r1"),
		strings.HasPrefix(d, "deepseek-chat"), strings.HasPrefix(d, "deepseek-reasoner"):
		return Limits{ContextWindow: 128_000, MaxTokens: 8_192}, true

	// xAI Grok
	case strings.HasPrefix(d, "grok-4-5"), strings.HasPrefix(d, "grok-4-6"), strings.HasPrefix(d, "grok-4-7"):
		return Limits{ContextWindow: 500_000, MaxTokens: 100_000, Multimodal: true}, true
	case strings.HasPrefix(d, "grok-4"), strings.HasPrefix(d, "grok-code"), strings.HasPrefix(d, "grok-chat"):
		return Limits{ContextWindow: 256_000, MaxTokens: 51_200, Multimodal: true}, true

	// Alibaba Qwen
	case strings.HasPrefix(d, "qwen3-7"), strings.HasPrefix(d, "qwen3-8-flash"):
		return Limits{ContextWindow: 1_000_000, MaxTokens: 65_536, Multimodal: true}, true
	case strings.HasPrefix(d, "qwen3"), strings.HasPrefix(d, "qwen-3"):
		return Limits{ContextWindow: 262_144, MaxTokens: 52_428, Multimodal: true}, true

	// Zhipu GLM
	case strings.HasPrefix(d, "glm-5-2"), strings.HasPrefix(d, "glm-5-3"):
		return Limits{ContextWindow: 1_000_000, MaxTokens: 131_072}, true
	case strings.HasPrefix(d, "glm-4-6"), strings.HasPrefix(d, "glm-4-7"), strings.HasPrefix(d, "glm-5"):
		return Limits{ContextWindow: 204_800, MaxTokens: 40_960}, true

	// Moonshot Kimi
	case strings.HasPrefix(d, "kimi-k3"):
		return Limits{ContextWindow: 1_048_576, MaxTokens: 131_072, Multimodal: true}, true
	case strings.HasPrefix(d, "kimi-k2"):
		return Limits{ContextWindow: 262_144, MaxTokens: 52_428, Multimodal: true}, true

	// MiniMax
	case strings.HasPrefix(d, "minimax-m3-1"):
		return Limits{ContextWindow: 1_000_000, MaxTokens: 200_000, Multimodal: true}, true
	case strings.HasPrefix(d, "minimax-m3"):
		return Limits{ContextWindow: 512_000, MaxTokens: 102_400, Multimodal: true}, true
	case strings.HasPrefix(d, "minimax-m2"):
		return Limits{ContextWindow: 204_800, MaxTokens: 40_960}, true

	// Hunyuan (hy3 / hy4)
	case strings.HasPrefix(d, "hy4"):
		return Limits{ContextWindow: 1_000_000, MaxTokens: 65_536, Multimodal: true}, true
	case strings.HasPrefix(d, "hy3"):
		return Limits{ContextWindow: 256_000, MaxTokens: 51_200}, true

	// Mistral
	case strings.HasPrefix(d, "mistral-large-4"):
		return Limits{ContextWindow: 524_288, MaxTokens: 104_857, Multimodal: true}, true
	case strings.HasPrefix(d, "mistral-large"), strings.HasPrefix(d, "codestral"):
		return Limits{ContextWindow: 256_000, MaxTokens: 32_768}, true
	}

	return Limits{}, false
}
