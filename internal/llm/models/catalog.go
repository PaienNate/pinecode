// Package models provides model specifications (context window, output limit,
// modalities, reasoning/tool/temperature capabilities, family, release date,
// and list prices) sourced directly from models.dev/api.json. It layers a
// runtime cache (populated by background models.dev sync or manual JSON import)
// over the verbatim embedded models.dev snapshot, followed by smart ID
// normalization and family heuristics.
package models

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"slices"
	"strings"
	"sync"

	"auth/internal/host/config"
)

// SourceURL is where background sync fetches the upstream models.dev catalog.
const SourceURL = "https://models.dev/api.json"

//go:embed models.dev.json.gz
var embeddedModelsDevGzip []byte

// Price is the catalog's USD list price per million tokens. A missing cache
// price means the ordinary input price applies, not a free cache read.
type Price struct {
	Input      float64  `json:"input"`
	Output     float64  `json:"output"`
	Reasoning  *float64 `json:"reasoning,omitempty"`
	Cached     *float64 `json:"cached,omitempty"`
	CacheWrite *float64 `json:"cache_write,omitempty"`
}

// Limits are the core sizing and vision flags used by compaction and image checks.
type Limits struct {
	// ContextWindow is the part of the window a prompt may take.
	ContextWindow int
	// MaxTokens is the answer's room; 0 when the catalog states none.
	MaxTokens int
	// Multimodal reports that the model reads images.
	Multimodal bool
}

// ModelSpec is the normalized full capability record for one model from models.dev.
type ModelSpec struct {
	ID                 string   `json:"id,omitempty"`
	Name               string   `json:"name,omitempty"`
	Family             string   `json:"family,omitempty"`
	ContextWindow      int      `json:"context_window"`
	InputLimit         int      `json:"input_limit,omitempty"`
	MaxTokens          int      `json:"max_tokens,omitempty"`
	InputModalities    []string `json:"input_modalities,omitempty"`
	OutputModalities   []string `json:"output_modalities,omitempty"`
	Multimodal         bool     `json:"multimodal,omitempty"`
	Attachment         bool     `json:"attachment,omitempty"`
	Reasoning          bool     `json:"reasoning,omitempty"`
	ReasoningEfforts   []string `json:"reasoning_efforts,omitempty"`
	ReasoningToggle    bool     `json:"reasoning_toggle,omitempty"`
	ReasoningBudgetMin int      `json:"reasoning_budget_min,omitempty"`
	ReasoningBudgetMax int      `json:"reasoning_budget_max,omitempty"`
	ToolCall           *bool    `json:"tool_call,omitempty"`
	Temperature        *bool    `json:"temperature,omitempty"`
	StructuredOutput   bool     `json:"structured_output,omitempty"`
	InterleavedField   string   `json:"interleaved_field,omitempty"`
	ReleaseDate        string   `json:"release_date,omitempty"`
	Knowledge          string   `json:"knowledge,omitempty"`
	OpenWeights        bool     `json:"open_weights,omitempty"`
	Price              *Price   `json:"price,omitempty"`
	// official is set when the entry came from a first-party vendor in models.dev.
	official bool
}

// Limits projects the spec onto the compact Limits view.
func (s ModelSpec) Limits() Limits {
	return Limits{
		ContextWindow: s.ContextWindow,
		MaxTokens:     s.MaxTokens,
		Multimodal:    s.Multimodal || slices.Contains(s.InputModalities, "image"),
	}
}

var (
	loadOnce sync.Once
	table    map[string]ModelSpec
)

// officialVendors are first-party model vendors in models.dev. When both a
// first-party vendor and an aggregator/gateway list the same model ID, the
// vendor's limits, capabilities, and pricing take precedence over the gateway's.
var officialVendors = map[string]bool{
	"openai":          true,
	"anthropic":       true,
	"google":          true,
	"google-vertex":   true,
	"deepseek":        true,
	"xai":             true,
	"alibaba":         true,
	"alibaba-cn":      true,
	"qwen":            true,
	"zhipuai":         true,
	"zai":             true,
	"zai-coding-plan": true,
	"moonshotai":      true,
	"moonshotai-cn":   true,
	"minimax":         true,
	"minimax-cn":      true,
	"mistral":         true,
	"baidu":           true,
	"tencent":         true,
	"cohere":          true,
	"meta":            true,
	"nvidia":          true,
	"stepfun":         true,
	"xiaomi":          true,
	"bytedance":       true,
	"perplexity":      true,
}

func decodeEmbeddedCatalog() map[string]ModelSpec {
	gr, err := gzip.NewReader(bytes.NewReader(embeddedModelsDevGzip))
	if err != nil {
		panic("models: embedded models.dev.json.gz: " + err.Error())
	}
	defer func() { _ = gr.Close() }()
	specs, err := extractModelsDevReader(gr)
	if err != nil {
		panic("models: parse embedded models.dev.json.gz: " + err.Error())
	}
	return specs
}

type rawReasoningOption struct {
	Type   string   `json:"type"`
	Values []string `json:"values"`
	Min    int      `json:"min"`
	Max    int      `json:"max"`
}

type rawModelsDevModel struct {
	ID               string               `json:"id"`
	Name             string               `json:"name"`
	Family           string               `json:"family"`
	Attachment       bool                 `json:"attachment"`
	Reasoning        bool                 `json:"reasoning"`
	ReasoningOptions []rawReasoningOption `json:"reasoning_options"`
	ToolCall         *bool                `json:"tool_call"`
	Temperature      *bool                `json:"temperature"`
	StructuredOutput bool                 `json:"structured_output"`
	Interleaved      any                  `json:"interleaved"`
	Knowledge        string               `json:"knowledge"`
	ReleaseDate      string               `json:"release_date"`
	OpenWeights      bool                 `json:"open_weights"`
	Limit            struct {
		Context int `json:"context"`
		Input   int `json:"input"`
		Output  int `json:"output"`
	} `json:"limit"`
	Modalities struct {
		Input  []string `json:"input"`
		Output []string `json:"output"`
	} `json:"modalities"`
	Cost *struct {
		Input      *float64 `json:"input"`
		Output     *float64 `json:"output"`
		Reasoning  *float64 `json:"reasoning"`
		Cached     *float64 `json:"cache_read"`
		CacheWrite *float64 `json:"cache_write"`
	} `json:"cost"`
}

func parseReasoningOptions(raw []rawReasoningOption) (efforts []string, toggle bool, budgetMin, budgetMax int) {
	for _, opt := range raw {
		switch strings.ToLower(strings.TrimSpace(opt.Type)) {
		case "toggle":
			toggle = true
		case "effort":
			for _, v := range opt.Values {
				lv := strings.ToLower(strings.TrimSpace(v))
				if lv != "" && !slices.Contains(efforts, lv) {
					efforts = append(efforts, lv)
				}
			}
		case "budget_tokens":
			if opt.Min > 0 {
				budgetMin = opt.Min
			}
			if opt.Max > 0 {
				budgetMax = opt.Max
			}
		}
	}
	return efforts, toggle, budgetMin, budgetMax
}

func parseInterleavedField(v any) string {
	switch x := v.(type) {
	case bool:
		if x {
			return "reasoning"
		}
	case map[string]any:
		if field, ok := x["field"].(string); ok {
			return strings.TrimSpace(field)
		}
	}
	return ""
}

func cleanModalities(raw []string) []string {
	if len(raw) == 0 {
		return nil
	}
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		v := strings.ToLower(strings.TrimSpace(item))
		if v == "" || slices.Contains(out, v) {
			continue
		}
		out = append(out, v)
	}
	return out
}

func mergeSpecs(primary, fallback ModelSpec) ModelSpec {
	out := primary
	if out.Name == "" {
		out.Name = fallback.Name
	}
	if out.Family == "" {
		out.Family = fallback.Family
	}
	if out.InputLimit == 0 {
		out.InputLimit = fallback.InputLimit
	}
	if len(out.InputModalities) == 0 {
		out.InputModalities = append([]string(nil), fallback.InputModalities...)
	}
	if len(out.OutputModalities) == 0 {
		out.OutputModalities = append([]string(nil), fallback.OutputModalities...)
	}
	if !out.Multimodal && fallback.Multimodal {
		out.Multimodal = true
		if len(out.InputModalities) > 0 && !slices.Contains(out.InputModalities, "image") {
			out.InputModalities = append(append([]string(nil), out.InputModalities...), "image")
		}
	}
	if !out.Attachment && fallback.Attachment {
		out.Attachment = true
	}
	if !out.Reasoning && fallback.Reasoning {
		out.Reasoning = true
	}
	if len(out.ReasoningEfforts) == 0 && len(fallback.ReasoningEfforts) > 0 {
		out.ReasoningEfforts = append([]string(nil), fallback.ReasoningEfforts...)
	}
	if !out.ReasoningToggle && fallback.ReasoningToggle {
		out.ReasoningToggle = true
	}
	if out.ReasoningBudgetMin == 0 {
		out.ReasoningBudgetMin = fallback.ReasoningBudgetMin
	}
	if out.ReasoningBudgetMax == 0 {
		out.ReasoningBudgetMax = fallback.ReasoningBudgetMax
	}
	if out.ToolCall == nil {
		out.ToolCall = fallback.ToolCall
	}
	if out.Temperature == nil {
		out.Temperature = fallback.Temperature
	}
	if !out.StructuredOutput && fallback.StructuredOutput {
		out.StructuredOutput = true
	}
	if out.InterleavedField == "" {
		out.InterleavedField = fallback.InterleavedField
	}
	if out.ReleaseDate == "" {
		out.ReleaseDate = fallback.ReleaseDate
	}
	if out.Knowledge == "" {
		out.Knowledge = fallback.Knowledge
	}
	if !out.OpenWeights && fallback.OpenWeights {
		out.OpenWeights = true
	}
	if out.Price == nil {
		out.Price = fallback.Price
	}
	return out
}

// extractModelsDev parses a full models.dev/api.json payload across ALL
// providers, preferring first-party vendor entries over gateways/aggregators.
// For gateway keys carrying a vendor prefix (e.g. "google/gemini-2.5-pro"),
// both the full key and the bare suffix are indexed when no vendor entry
// already claims the bare suffix.
func extractModelsDev(api []byte) (map[string]ModelSpec, error) {
	return extractModelsDevReader(bytes.NewReader(api))
}

func extractModelsDevReader(r io.Reader) (map[string]ModelSpec, error) {
	var catalog map[string]struct {
		Models map[string]rawModelsDevModel `json:"models"`
	}
	if err := json.NewDecoder(r).Decode(&catalog); err != nil {
		return nil, fmt.Errorf("read models.dev catalog: %w", err)
	}

	type pickSpec struct {
		spec   ModelSpec
		vendor bool
	}

	picked := map[string]pickSpec{}
	validNum := func(v float64) bool { return v >= 0 && !math.IsInf(v, 0) && !math.IsNaN(v) }

	record := func(key string, cur pickSpec) {
		prev, seen := picked[key]
		if !seen {
			picked[key] = cur
			return
		}
		switch {
		case cur.vendor && !prev.vendor:
			cur.spec = mergeSpecs(cur.spec, prev.spec)
			picked[key] = cur
		case !cur.vendor && prev.vendor:
			prev.spec = mergeSpecs(prev.spec, cur.spec)
			picked[key] = prev
		case smallerSpec(cur.spec, prev.spec):
			cur.spec = mergeSpecs(cur.spec, prev.spec)
			picked[key] = cur
		default:
			prev.spec = mergeSpecs(prev.spec, cur.spec)
			picked[key] = prev
		}
	}

	for _, provider := range slices.Sorted(maps.Keys(catalog)) {
		p := catalog[provider]
		vendor := officialVendors[provider]
		for _, id := range slices.Sorted(maps.Keys(p.Models)) {
			m := p.Models[id]
			cleanID := strings.TrimSpace(id)
			if cleanID == "" {
				continue
			}

			window, out := m.Limit.Context, m.Limit.Output
			if in := m.Limit.Input; in > 0 && in < window {
				window = in
			} else if window > 0 {
				out = min(out, window*(100-config.CompactionDefaultThresholdPercent)/100)
			}
			if window <= 0 {
				continue
			}

			inMods := cleanModalities(m.Modalities.Input)
			outMods := cleanModalities(m.Modalities.Output)
			multimodal := slices.Contains(inMods, "image")

			var price *Price
			if c := m.Cost; c != nil && c.Input != nil && c.Output != nil && validNum(*c.Input) && validNum(*c.Output) {
				p := Price{Input: *c.Input, Output: *c.Output}
				if c.Reasoning != nil && validNum(*c.Reasoning) {
					v := *c.Reasoning
					p.Reasoning = &v
				}
				if c.Cached != nil && validNum(*c.Cached) {
					v := *c.Cached
					p.Cached = &v
				}
				if c.CacheWrite != nil && validNum(*c.CacheWrite) {
					v := *c.CacheWrite
					p.CacheWrite = &v
				}
				price = &p
			}

			efforts, toggle, budgetMin, budgetMax := parseReasoningOptions(m.ReasoningOptions)

			spec := ModelSpec{
				ID:                 cleanID,
				Name:               strings.TrimSpace(m.Name),
				Family:             strings.TrimSpace(m.Family),
				ContextWindow:      window,
				InputLimit:         max(m.Limit.Input, 0),
				MaxTokens:          max(out, 0),
				InputModalities:    inMods,
				OutputModalities:   outMods,
				Multimodal:         multimodal,
				Attachment:         m.Attachment || multimodal || slices.Contains(inMods, "pdf"),
				Reasoning:          m.Reasoning || len(efforts) > 0 || toggle || budgetMax > 0,
				ReasoningEfforts:   efforts,
				ReasoningToggle:    toggle,
				ReasoningBudgetMin: budgetMin,
				ReasoningBudgetMax: budgetMax,
				ToolCall:           m.ToolCall,
				Temperature:        m.Temperature,
				StructuredOutput:   m.StructuredOutput,
				InterleavedField:   parseInterleavedField(m.Interleaved),
				ReleaseDate:        strings.TrimSpace(m.ReleaseDate),
				Knowledge:          strings.TrimSpace(m.Knowledge),
				OpenWeights:        m.OpenWeights,
				Price:              price,
				official:           vendor,
			}

			cur := pickSpec{spec: spec, vendor: vendor}
			record(cleanID, cur)
			if idx := strings.LastIndex(cleanID, "/"); idx >= 0 && idx < len(cleanID)-1 {
				bare := cleanID[idx+1:]
				bareSpec := spec
				bareSpec.ID = bare
				bareSpec.official = false
				record(bare, pickSpec{spec: bareSpec, vendor: false})
			}
		}
	}

	if len(picked) == 0 {
		return nil, errors.New("models.dev lists no model with a context window")
	}

	out := make(map[string]ModelSpec, len(picked))
	for id, p := range picked {
		out[id] = p.spec
	}
	return out, nil
}

// smallerSpec orders two specs conservatively: smaller context window first,
// then smaller max_tokens where 0 (unknown) counts as the largest.
func smallerSpec(a, b ModelSpec) bool {
	if a.ContextWindow != b.ContextWindow {
		return a.ContextWindow < b.ContextWindow
	}
	known := func(n int) int {
		if n == 0 {
			return int(^uint(0) >> 1)
		}
		return n
	}
	return known(a.MaxTokens) < known(b.MaxTokens)
}
