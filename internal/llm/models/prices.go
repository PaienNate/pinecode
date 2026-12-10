package models

import (
	_ "embed"
	"encoding/json"
	"errors"
	"strings"
	"sync"
)

// Price is the catalog's USD list price per million tokens. A missing cache
// price means the ordinary input price applies, not a free cache read.
type Price struct {
	Input  float64  `json:"input"`
	Output float64  `json:"output"`
	Cached *float64 `json:"cached,omitempty"`
}

const PricesPath = "internal/llm/models/prices.json"

//go:embed prices.json
var priceSnapshot []byte
var priceOnce sync.Once
var priceTable map[string]Price

// LookupPrice reads the merged catalog (runtime overlay + embedded snapshot)
// with the same smart ID normalization as Lookup, without any network access.
func LookupPrice(id string) (Price, bool) {
	id = strings.TrimSpace(id)
	if id == "" {
		return Price{}, false
	}
	if _, base := parseBracketedWindow(id); base != "" {
		id = base
	}
	if p, ok := lookupMergedPrice(id); ok {
		return p, true
	}
	for _, cand := range normalizedCandidates(id) {
		if p, ok := lookupMergedPrice(cand); ok {
			return p, true
		}
	}
	return Price{}, false
}

// CompactPrices follows extractModelsDev's vendor precedence across all
// providers in models.dev/api.json.
func CompactPrices(api []byte) ([]byte, error) {
	_, prices, err := extractModelsDev(api)
	if err != nil {
		return nil, err
	}
	if len(prices) == 0 {
		return nil, errors.New("models.dev lists no supported model prices")
	}
	b, err := json.MarshalIndent(prices, "", "  ")
	return append(b, '\n'), err
}
