// Package models provides model specifications (context window, output limit,
// multimodal capability, and list prices) for models whose provider API does
// not advertise them. It layers a runtime cache (populated by background
// models.dev sync or manual JSON import) over the embedded models.json
// snapshot, followed by smart ID normalization and family heuristics.
package models

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"sync"

	"auth/internal/config"
)

// SourceURL is where `make models-catalog` and background sync read the
// upstream catalog from.
const SourceURL = "https://models.dev/api.json"

// Path is models.json relative to the repository root.
const Path = "internal/llm/models/models.json"

//go:embed models.json
var snapshot []byte

// Limits are what the settings screen and runtime know about a model.
type Limits struct {
	// ContextWindow is the part of the window a prompt may take.
	ContextWindow int
	// MaxTokens is the answer's room; 0 when the catalog states none.
	MaxTokens int
	// Multimodal reports that the model reads images.
	Multimodal bool
}

// entry is one line of models.json: the window, max_tokens, and 1 when the
// model reads images, else 0.
type entry [3]int

var (
	loadOnce sync.Once
	table    map[string]entry
)

// officialVendors are first-party model vendors in models.dev. When both a
// first-party vendor and an aggregator/gateway list the same model ID, the
// vendor's limits and pricing take precedence over the gateway's.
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

// extractModelsDev parses a full models.dev/api.json payload across ALL
// providers, preferring first-party vendor numbers over gateways/aggregators.
// For gateway keys carrying a vendor prefix (e.g. "google/gemini-2.5-pro"),
// both the full key and the bare suffix are indexed when no vendor entry
// already claims the bare suffix.
func extractModelsDev(api []byte) (map[string]entry, map[string]Price, error) {
	var catalog map[string]struct {
		Models map[string]struct {
			Limit struct {
				Context int `json:"context"`
				Input   int `json:"input"`
				Output  int `json:"output"`
			} `json:"limit"`
			Modalities struct {
				Input []string `json:"input"`
			} `json:"modalities"`
			Cost *struct {
				Input  *float64 `json:"input"`
				Output *float64 `json:"output"`
				Cached *float64 `json:"cache_read"`
			} `json:"cost"`
		} `json:"models"`
	}
	if err := json.Unmarshal(api, &catalog); err != nil {
		return nil, nil, fmt.Errorf("read models.dev catalog: %w", err)
	}

	type pickLimit struct {
		limits entry
		vendor bool
	}
	type pickPrice struct {
		price  Price
		vendor bool
	}

	pickedLimits := map[string]pickLimit{}
	pickedPrices := map[string]pickPrice{}

	validNum := func(v float64) bool { return v >= 0 && !math.IsInf(v, 0) && !math.IsNaN(v) }
	recordLimit := func(key string, cur pickLimit) {
		prev, seen := pickedLimits[key]
		if !seen || cur.vendor && !prev.vendor || cur.vendor == prev.vendor && smaller(cur.limits, prev.limits) {
			pickedLimits[key] = cur
		}
	}
	recordPrice := func(key string, cur pickPrice) {
		prev, seen := pickedPrices[key]
		if !seen || cur.vendor && !prev.vendor {
			pickedPrices[key] = cur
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
			if window > 0 {
				image := 0
				if slices.Contains(m.Modalities.Input, "image") {
					image = 1
				}
				cur := pickLimit{limits: entry{window, max(out, 0), image}, vendor: vendor}
				recordLimit(cleanID, cur)
				if idx := strings.LastIndex(cleanID, "/"); idx >= 0 && idx < len(cleanID)-1 {
					bare := cleanID[idx+1:]
					recordLimit(bare, pickLimit{limits: cur.limits, vendor: false})
				}
			}

			if c := m.Cost; c != nil && c.Input != nil && c.Output != nil && validNum(*c.Input) && validNum(*c.Output) && (c.Cached == nil || validNum(*c.Cached)) {
				cur := pickPrice{price: Price{Input: *c.Input, Output: *c.Output, Cached: c.Cached}, vendor: vendor}
				recordPrice(cleanID, cur)
				if idx := strings.LastIndex(cleanID, "/"); idx >= 0 && idx < len(cleanID)-1 {
					bare := cleanID[idx+1:]
					recordPrice(bare, pickPrice{price: cur.price, vendor: false})
				}
			}
		}
	}

	if len(pickedLimits) == 0 {
		return nil, nil, errors.New("models.dev lists no model with a context window")
	}

	outLimits := make(map[string]entry, len(pickedLimits))
	for id, p := range pickedLimits {
		outLimits[id] = p.limits
	}
	outPrices := make(map[string]Price, len(pickedPrices))
	for id, p := range pickedPrices {
		outPrices[id] = p.price
	}
	return outLimits, outPrices, nil
}

// Compact turns models.dev's api.json into models.json: one line per model id
// across all providers, sorted, with its window, its max_tokens and whether it
// reads images (modalities.input names "image").
func Compact(api []byte) ([]byte, error) {
	out, _, err := extractModelsDev(api)
	if err != nil {
		return nil, err
	}
	return render(out), nil
}

// render writes the table as models.json: one model per line, sorted by id, so
// a refresh reads as a diff of the models that moved.
func render(table map[string]entry) []byte {
	var b bytes.Buffer
	b.WriteString("{\n")
	for i, id := range slices.Sorted(maps.Keys(table)) {
		key, _ := json.Marshal(id)
		fmt.Fprintf(&b, "%s:[%d,%d,%d]", key, table[id][0], table[id][1], table[id][2])
		if i < len(table)-1 {
			b.WriteByte(',')
		}
		b.WriteByte('\n')
	}
	b.WriteString("}\n")
	return b.Bytes()
}

// smaller orders two [window, max_tokens] pairs: the smaller window first, then
// the smaller max_tokens, where 0 (unknown) counts as the largest.
func smaller(a, b entry) bool {
	if a[0] != b[0] {
		return a[0] < b[0]
	}
	known := func(n int) int {
		if n == 0 {
			return int(^uint(0) >> 1)
		}
		return n
	}
	return known(a[1]) < known(b[1])
}

// Changes says how next differs from prev, both in the models.json format:
// the counts and the first ids of each kind.
func Changes(prev, next []byte) (string, error) {
	var a, b map[string]entry
	if len(prev) > 0 {
		if err := json.Unmarshal(prev, &a); err != nil {
			return "", fmt.Errorf("read the current models.json: %w", err)
		}
	}
	if err := json.Unmarshal(next, &b); err != nil {
		return "", err
	}
	var added, removed, changed []string
	for id, v := range b {
		if old, ok := a[id]; !ok {
			added = append(added, id)
		} else if old != v {
			changed = append(changed, id)
		}
	}
	for id := range a {
		if _, ok := b[id]; !ok {
			removed = append(removed, id)
		}
	}
	var s strings.Builder
	fmt.Fprintf(&s, "%d models: %d added, %d removed, %d changed\n", len(b), len(added), len(removed), len(changed))
	for _, group := range []struct {
		name string
		ids  []string
	}{{"added", added}, {"removed", removed}, {"changed", changed}} {
		if len(group.ids) == 0 {
			continue
		}
		slices.Sort(group.ids)
		if len(group.ids) > 10 {
			group.ids = append(group.ids[:10], "...")
		}
		fmt.Fprintf(&s, "  %s: %s\n", group.name, strings.Join(group.ids, ", "))
	}
	return s.String(), nil
}
