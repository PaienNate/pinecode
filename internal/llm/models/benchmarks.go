package models

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// BenchmarksFormatVersion is the schema version for cached benchmark JSON files.
	BenchmarksFormatVersion = 1

	// CommandCodeModelsPageURL publishes unified Artificial Analysis Intelligence
	// scores and concise model descriptions across major labs.
	CommandCodeModelsPageURL = "https://commandcode.ai/models"

	// CommandCodePlanDocsBaseURL serves per-plan eligible model tables (e.g. /goat).
	CommandCodePlanDocsBaseURL = "https://commandcode.ai/docs/plans/"

	// AAIntelligenceMirrorURL is a public mirror of Artificial Analysis Intelligence Index.
	AAIntelligenceMirrorURL = "https://raw.githubusercontent.com/EvanZhouDev/ai-model-index/main/data/llm/aa-intelligence.json"

	// AACodingMirrorURL is a public mirror of Artificial Analysis Coding Index.
	AACodingMirrorURL = "https://raw.githubusercontent.com/EvanZhouDev/ai-model-index/main/data/llm/aa-coding.json"

	// ArtificialAnalysisAPIURL is the official Artificial Analysis v2 endpoint
	// (used automatically when ARTIFICIAL_ANALYSIS_API_KEY is set).
	ArtificialAnalysisAPIURL = "https://artificialanalysis.ai/api/v2/language/models"

	benchmarksHTTPTimeout = 25 * time.Second
	maxBenchmarkBodyBytes = 8 << 20
)

//go:embed benchmarks.snapshot.json
var embeddedBenchmarksJSON []byte

// ModelBenchmark holds cross-provider capability scores on a unified scale
// (Artificial Analysis Intelligence / Coding Index, 0-100) plus a concise summary.
type ModelBenchmark struct {
	Name         string  `json:"name,omitempty"`
	Intelligence float64 `json:"intelligence,omitempty"`
	Coding       float64 `json:"coding,omitempty"`
	Summary      string  `json:"summary,omitempty"`
	Source       string  `json:"source,omitempty"`
}

// PlanModelAllowance records whether a model is included in a vendor subscription
// plan (e.g. Command Code GOAT) and its monthly credit pool or free status.
type PlanModelAllowance struct {
	Slug           string `json:"slug,omitempty"`
	Name           string `json:"name,omitempty"`
	Eligible       bool   `json:"eligible"`
	MonthlyCredits string `json:"monthly_credits,omitempty"`
	Free           bool   `json:"free,omitempty"`
}

// ProviderPlanBinding remembers a configured provider's detected subscription tier.
type ProviderPlanBinding struct {
	Vendor    string `json:"vendor"`
	Plan      string `json:"plan"`
	PlanLabel string `json:"plan_label,omitempty"`
}

// BenchmarkDocument is the on-disk and embedded representation of unified model
// benchmarks, plan eligibility tables, and detected provider plan bindings.
type BenchmarkDocument struct {
	Version       int                                      `json:"version"`
	UpdatedAt     int64                                    `json:"updated_at,omitempty"`
	Benchmarks    map[string]ModelBenchmark                `json:"benchmarks"`
	Plans         map[string]map[string]PlanModelAllowance `json:"plans,omitempty"`
	ProviderPlans map[string]ProviderPlanBinding           `json:"provider_plans,omitempty"`
}

type benchmarkRuntimeStore struct {
	mu            sync.RWMutex
	once          sync.Once
	cachePath     string
	embedded      BenchmarkDocument
	overlay       *BenchmarkDocument
	providerPlans map[string]ProviderPlanBinding
	syncing       bool
}

var benchStore = &benchmarkRuntimeStore{
	providerPlans: map[string]ProviderPlanBinding{},
}

func ensureBenchmarksLoaded() {
	benchStore.once.Do(func() {
		var doc BenchmarkDocument
		if err := json.Unmarshal(embeddedBenchmarksJSON, &doc); err == nil {
			if doc.Benchmarks == nil {
				doc.Benchmarks = map[string]ModelBenchmark{}
			}
			if doc.Plans == nil {
				doc.Plans = map[string]map[string]PlanModelAllowance{}
			}
			benchStore.embedded = doc
		}
	})
}

// ConfigureBenchmarksStore binds the disk cache path for synced benchmarks and
// plan eligibility data, loading any previously saved file.
func ConfigureBenchmarksStore(cachePath string) error {
	ensureBenchmarksLoaded()
	cachePath = strings.TrimSpace(cachePath)

	benchStore.mu.Lock()
	benchStore.cachePath = cachePath
	benchStore.overlay = nil
	benchStore.providerPlans = map[string]ProviderPlanBinding{}
	benchStore.mu.Unlock()

	if cachePath == "" {
		return nil
	}
	raw, err := os.ReadFile(cachePath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	var doc BenchmarkDocument
	if err := json.Unmarshal(raw, &doc); err != nil {
		return err
	}
	benchStore.mu.Lock()
	if len(doc.Benchmarks) > 0 || len(doc.Plans) > 0 {
		if doc.Benchmarks == nil {
			doc.Benchmarks = map[string]ModelBenchmark{}
		}
		if doc.Plans == nil {
			doc.Plans = map[string]map[string]PlanModelAllowance{}
		}
		benchStore.overlay = &doc
	}
	for pid, binding := range doc.ProviderPlans {
		if pid != "" && binding.Vendor != "" && binding.Plan != "" {
			benchStore.providerPlans[pid] = binding
		}
	}
	benchStore.mu.Unlock()
	return nil
}

// SetProviderPlan caches a provider's detected subscription plan (e.g.
// vendor="commandcode", plan="goat", label="GOAT") and persists it to disk.
func SetProviderPlan(providerID, vendor, plan, planLabel string) {
	providerID = strings.TrimSpace(providerID)
	vendor = strings.ToLower(strings.TrimSpace(vendor))
	plan = strings.ToLower(strings.TrimSpace(plan))
	planLabel = strings.TrimSpace(planLabel)
	if providerID == "" || vendor == "" || plan == "" {
		return
	}
	ensureBenchmarksLoaded()
	benchStore.mu.Lock()
	prev, exists := benchStore.providerPlans[providerID]
	next := ProviderPlanBinding{Vendor: vendor, Plan: plan, PlanLabel: planLabel}
	if exists && prev == next {
		benchStore.mu.Unlock()
		return
	}
	benchStore.providerPlans[providerID] = next
	snap := snapshotBenchmarkDocLocked()
	path := benchStore.cachePath
	benchStore.mu.Unlock()
	_ = writeBenchmarkDoc(path, snap)
}

// ProviderPlan returns the cached subscription binding for a provider, if known.
func ProviderPlan(providerID string) (ProviderPlanBinding, bool) {
	ensureBenchmarksLoaded()
	benchStore.mu.RLock()
	defer benchStore.mu.RUnlock()
	b, ok := benchStore.providerPlans[strings.TrimSpace(providerID)]
	return b, ok
}

func snapshotBenchmarkDocLocked() BenchmarkDocument {
	doc := BenchmarkDocument{
		Version:       BenchmarksFormatVersion,
		Benchmarks:    map[string]ModelBenchmark{},
		Plans:         map[string]map[string]PlanModelAllowance{},
		ProviderPlans: map[string]ProviderPlanBinding{},
	}
	if benchStore.overlay != nil {
		doc.UpdatedAt = benchStore.overlay.UpdatedAt
		maps.Copy(doc.Benchmarks, benchStore.overlay.Benchmarks)
		for pk, pv := range benchStore.overlay.Plans {
			cp := make(map[string]PlanModelAllowance, len(pv))
			maps.Copy(cp, pv)
			doc.Plans[pk] = cp
		}
	}
	maps.Copy(doc.ProviderPlans, benchStore.providerPlans)
	return doc
}

func writeBenchmarkDoc(path string, doc BenchmarkDocument) error {
	if strings.TrimSpace(path) == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	encoded, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(encoded, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

var (
	benchNonAlnumRe   = regexp.MustCompile(`[^a-z0-9]+`)
	benchParenRe      = regexp.MustCompile(`\s*\([^)]*\)\s*`)
	benchTagSuffixRe  = regexp.MustCompile(`:(free|thinking|extended|exacto|nitro|floor|online)$`)
	benchDateSuffixRe = regexp.MustCompile(`-(?:\d{8}|\d{4}-\d{2}-\d{2})$`)
	benchTableRe      = regexp.MustCompile(`(?is)<table[^>]*>(.*?)</table>`)
	benchRowRe        = regexp.MustCompile(`(?is)<tr[^>]*>(.*?)</tr>`)
	benchCellRe       = regexp.MustCompile(`(?is)<td[^>]*>(.*?)</td>`)
	benchTagRe        = regexp.MustCompile(`<[^>]+>`)
	benchSpaceRe      = regexp.MustCompile(`\s+`)
	benchSlugHrefRe   = regexp.MustCompile(`href="/models/([^"]+)"`)
	benchLDJSONRe     = regexp.MustCompile(`(?is)<script[^>]*type="application/ld\+json"[^>]*>(.*?)</script>`)
	benchSplitNameRe  = regexp.MustCompile(`\s+(?:Free|Off-peak|Deal|Until)\b`)
	benchLatestRe     = regexp.MustCompile(`(?i)\s*\(latest\)\s*$`)
)

func normalizeBenchmarkKey(raw string, keepFree bool) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return ""
	}
	if idx := strings.LastIndex(s, "/"); idx >= 0 {
		s = s[idx+1:]
	}
	isFree := strings.HasSuffix(s, ":free") || strings.HasSuffix(s, "-free")
	s = benchParenRe.ReplaceAllString(s, " ")
	s = benchTagSuffixRe.ReplaceAllString(s, "")
	s = benchNonAlnumRe.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-")
	if isFree && keepFree && !strings.HasSuffix(s, "-free") {
		s += "-free"
	}
	return s
}

func benchmarkCandidates(modelID, modelName string, keepFree bool) []string {
	seen := map[string]bool{}
	var out []string
	add := func(k string) {
		k = strings.Trim(k, "-")
		if k != "" && !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	for _, raw := range []string{modelID, modelName} {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		if keepFree {
			add(normalizeBenchmarkKey(raw, true))
		}
		base := normalizeBenchmarkKey(raw, false)
		add(base)
		// Strip trailing release date (e.g. claude-haiku-4-5-20251001 -> claude-haiku-4-5).
		noDate := benchDateSuffixRe.ReplaceAllString(base, "")
		add(noDate)
		// Strip relay/noise suffixes that preserve the underlying model weights.
		for _, suffix := range []string{"-uncensored", "-latest", "-contributor", "-preview", "-paid", "-experimental"} {
			if strings.HasSuffix(noDate, suffix) {
				add(strings.TrimSuffix(noDate, suffix))
			}
			if strings.HasSuffix(base, suffix) {
				add(strings.TrimSuffix(base, suffix))
			}
		}
	}
	return out
}

// BenchmarkListItem is one deduplicated entry in the global model leaderboard.
type BenchmarkListItem struct {
	Key          string
	Name         string
	Intelligence float64
	Coding       float64
	Summary      string
	Source       string
}

// ListBenchmarks returns all scored models from the merged benchmark catalog
// (embedded baseline + synced overlay), deduplicated by display name and sorted
// by Intelligence descending.
func ListBenchmarks() ([]BenchmarkListItem, int64) {
	ensureBenchmarksLoaded()
	benchStore.mu.RLock()
	merged := make(map[string]ModelBenchmark, len(benchStore.embedded.Benchmarks))
	updatedAt := benchStore.embedded.UpdatedAt
	maps.Copy(merged, benchStore.embedded.Benchmarks)
	if benchStore.overlay != nil {
		if benchStore.overlay.UpdatedAt > updatedAt {
			updatedAt = benchStore.overlay.UpdatedAt
		}
		for k, v := range benchStore.overlay.Benchmarks {
			merged[k] = mergeBenchmark(merged[k], v)
		}
	}
	benchStore.mu.RUnlock()

	byName := make(map[string]BenchmarkListItem, len(merged))
	for k, v := range merged {
		if v.Intelligence <= 0 && v.Coding <= 0 {
			continue
		}
		name := strings.TrimSpace(v.Name)
		if name == "" {
			name = k
		}
		dedupKey := strings.ToLower(name)
		cur, exists := byName[dedupKey]
		if !exists {
			byName[dedupKey] = BenchmarkListItem{
				Key:          k,
				Name:         name,
				Intelligence: v.Intelligence,
				Coding:       v.Coding,
				Summary:      v.Summary,
				Source:       v.Source,
			}
			continue
		}
		if v.Intelligence > cur.Intelligence {
			cur.Intelligence = v.Intelligence
			cur.Key = k
		}
		if v.Coding > cur.Coding {
			cur.Coding = v.Coding
		}
		if cur.Summary == "" && v.Summary != "" {
			cur.Summary = v.Summary
		}
		if cur.Source == "" && v.Source != "" {
			cur.Source = v.Source
		}
		byName[dedupKey] = cur
	}

	out := make([]BenchmarkListItem, 0, len(byName))
	for _, item := range byName {
		out = append(out, item)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Intelligence != out[j].Intelligence {
			return out[i].Intelligence > out[j].Intelligence
		}
		if out[i].Coding != out[j].Coding {
			return out[i].Coding > out[j].Coding
		}
		return out[i].Name < out[j].Name
	})
	return out, updatedAt
}

// LookupBenchmark returns the unified capability benchmark for any model across
// any provider using smart ID/name normalization.
func LookupBenchmark(modelID, modelName string) (ModelBenchmark, bool) {
	ensureBenchmarksLoaded()
	candidates := benchmarkCandidates(modelID, modelName, false)
	if len(candidates) == 0 {
		return ModelBenchmark{}, false
	}

	benchStore.mu.RLock()
	defer benchStore.mu.RUnlock()

	for _, key := range candidates {
		if benchStore.overlay != nil {
			if b, ok := benchStore.overlay.Benchmarks[key]; ok {
				return b, true
			}
		}
		if b, ok := benchStore.embedded.Benchmarks[key]; ok {
			return b, true
		}
	}
	return ModelBenchmark{}, false
}

// LookupPlanAllowance checks whether a model is included in a vendor plan (such
// as "commandcode" + "goat"). The second return value is false only when no
// catalog is known for that vendor/plan combination.
func LookupPlanAllowance(vendor, plan, modelID, modelName string) (PlanModelAllowance, bool) {
	ensureBenchmarksLoaded()
	planKey := strings.ToLower(strings.TrimSpace(vendor)) + ":" + strings.ToLower(strings.TrimSpace(plan))
	if planKey == ":" {
		return PlanModelAllowance{}, false
	}

	benchStore.mu.RLock()
	defer benchStore.mu.RUnlock()

	var planMap map[string]PlanModelAllowance
	if benchStore.overlay != nil {
		planMap = benchStore.overlay.Plans[planKey]
	}
	if len(planMap) == 0 {
		planMap = benchStore.embedded.Plans[planKey]
	}
	if len(planMap) == 0 {
		return PlanModelAllowance{}, false
	}

	// Free variants (e.g. meta/muse-ember-1.1:free) check "-free" first so they
	// match the Free row instead of the paid allowance row.
	wantFree := strings.HasSuffix(strings.ToLower(strings.TrimSpace(modelID)), ":free")
	candidates := benchmarkCandidates(modelID, modelName, wantFree)
	for _, key := range candidates {
		if allowance, ok := planMap[key]; ok {
			return allowance, true
		}
	}
	return PlanModelAllowance{Eligible: false}, true
}

// SyncBenchmarks refreshes unified cross-provider benchmarks and Command Code
// plan eligibility tables from public upstream sources. Any failed source is
// absorbed gracefully so cached/embedded data stays intact.
func SyncBenchmarks(ctx context.Context, extraCommandCodePlans ...string) error {
	ensureBenchmarksLoaded()

	benchStore.mu.Lock()
	if benchStore.syncing {
		benchStore.mu.Unlock()
		return nil
	}
	benchStore.syncing = true
	planSet := map[string]bool{"goat": true}
	for _, b := range benchStore.providerPlans {
		if b.Vendor == "commandcode" && b.Plan != "" {
			planSet[b.Plan] = true
		}
	}
	for _, p := range extraCommandCodePlans {
		if p = strings.ToLower(strings.TrimSpace(p)); p != "" {
			planSet[p] = true
		}
	}
	benchStore.mu.Unlock()

	defer func() {
		benchStore.mu.Lock()
		benchStore.syncing = false
		benchStore.mu.Unlock()
	}()

	client := &http.Client{Timeout: benchmarksHTTPTimeout}
	mergedBench := map[string]ModelBenchmark{}
	mergedPlans := map[string]map[string]PlanModelAllowance{}
	var errs []error

	// 1. Primary zero-key source: Command Code global models catalog (140+ models,
	//    Artificial Analysis Intelligence scores + concise descriptions).
	if body, err := fetchText(ctx, client, CommandCodeModelsPageURL, nil); err == nil {
		parsed := parseCommandCodeModelsPage(body)
		for k, v := range parsed {
			mergedBench[k] = mergeBenchmark(mergedBench[k], v)
		}
	} else {
		errs = append(errs, err)
	}

	// 2. Public Artificial Analysis mirrors (Intelligence + Coding).
	if body, err := fetchText(ctx, client, AAIntelligenceMirrorURL, nil); err == nil {
		for k, v := range parseAAMirrorJSON(body, false) {
			mergedBench[k] = mergeBenchmark(mergedBench[k], v)
		}
	} else {
		errs = append(errs, err)
	}
	if body, err := fetchText(ctx, client, AACodingMirrorURL, nil); err == nil {
		for k, v := range parseAAMirrorJSON(body, true) {
			mergedBench[k] = mergeBenchmark(mergedBench[k], v)
		}
	} else {
		errs = append(errs, err)
	}

	// 3. Optional official Artificial Analysis API v2 when user supplies a free key.
	if aaKey := strings.TrimSpace(os.Getenv("ARTIFICIAL_ANALYSIS_API_KEY")); aaKey != "" {
		if body, err := fetchText(ctx, client, ArtificialAnalysisAPIURL, map[string]string{"x-api-key": aaKey}); err == nil {
			for k, v := range parseOfficialAAJSON(body) {
				mergedBench[k] = mergeBenchmark(mergedBench[k], v)
			}
		} else {
			errs = append(errs, err)
		}
	}

	// 4. Command Code plan eligibility tables (GOAT, Go, Pro, Max).
	for plan := range planSet {
		docSlug := commandCodePlanDocSlug(plan)
		if docSlug == "" {
			continue
		}
		if body, err := fetchText(ctx, client, CommandCodePlanDocsBaseURL+docSlug, nil); err == nil {
			entries, planBench := parseCommandCodePlanPage(body)
			if len(entries) > 0 {
				mergedPlans["commandcode:"+plan] = entries
			}
			for k, v := range planBench {
				mergedBench[k] = mergeBenchmark(mergedBench[k], v)
			}
		} else {
			errs = append(errs, err)
		}
	}

	if len(mergedBench) == 0 && len(mergedPlans) == 0 {
		return errors.Join(errs...)
	}

	benchStore.mu.Lock()
	next := snapshotBenchmarkDocLocked()
	next.UpdatedAt = time.Now().UnixMilli()
	for k, v := range mergedBench {
		next.Benchmarks[k] = mergeBenchmark(next.Benchmarks[k], v)
	}
	for pk, pv := range mergedPlans {
		next.Plans[pk] = pv
	}
	benchStore.overlay = &next
	path := benchStore.cachePath
	benchStore.mu.Unlock()

	return writeBenchmarkDoc(path, next)
}

func commandCodePlanDocSlug(plan string) string {
	switch strings.ToLower(strings.TrimSpace(plan)) {
	case "goat", "individual-goat":
		return "goat"
	case "go", "individual-go":
		return "go"
	case "pro", "individual-pro", "teams-pro":
		return "pro"
	case "max", "individual-max", "ultra", "individual-ultra":
		return "max"
	default:
		return ""
	}
}

// CommandCodePlanSlug normalizes a Command Code plan ID (e.g. "individual-goat")
// onto its canonical short tier key ("goat", "go", "pro", "max").
func CommandCodePlanSlug(planID string) string {
	id := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(planID)), "_", "-")
	switch {
	case strings.Contains(id, "goat"):
		return "goat"
	case strings.Contains(id, "ultra"):
		return "ultra"
	case strings.Contains(id, "max"):
		return "max"
	case strings.Contains(id, "pro"):
		return "pro"
	case id == "go" || strings.HasPrefix(id, "individual-go"):
		return "go"
	default:
		return ""
	}
}

func mergeBenchmark(existing, incoming ModelBenchmark) ModelBenchmark {
	out := existing
	if out.Name == "" {
		out.Name = incoming.Name
	}
	if incoming.Intelligence > 0 && (out.Intelligence <= 0 || incoming.Source == "artificial-analysis-api") {
		out.Intelligence = incoming.Intelligence
	}
	if incoming.Coding > 0 && (out.Coding <= 0 || incoming.Source == "artificial-analysis-api") {
		out.Coding = incoming.Coding
	}
	if out.Summary == "" && incoming.Summary != "" {
		out.Summary = incoming.Summary
	}
	if incoming.Source != "" && (out.Source == "" || incoming.Source == "artificial-analysis-api") {
		out.Source = incoming.Source
	}
	return out
}

func fetchText(ctx context.Context, client *http.Client, target string, headers map[string]string) ([]byte, error) {
	reqCtx, cancel := context.WithTimeout(ctx, benchmarksHTTPTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "PineCode/models-catalog")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("fetch %s: HTTP %d", target, resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, maxBenchmarkBodyBytes))
}

func stripHTMLCell(raw string) string {
	s := benchTagRe.ReplaceAllString(raw, " ")
	s = html.UnescapeString(s)
	return strings.TrimSpace(benchSpaceRe.ReplaceAllString(s, " "))
}

func cleanModelDisplayName(raw string) string {
	parts := benchSplitNameRe.Split(raw, 2)
	base := strings.TrimSpace(parts[0])
	base = benchLatestRe.ReplaceAllString(base, "")
	return strings.TrimSpace(base)
}

func parseCommandCodeModelsPage(body []byte) map[string]ModelBenchmark {
	raw := string(body)
	descByKey := map[string]string{}
	for _, match := range benchLDJSONRe.FindAllStringSubmatch(raw, -1) {
		var obj map[string]any
		if json.Unmarshal([]byte(match[1]), &obj) != nil {
			continue
		}
		for _, field := range []string{"itemListElement", "hasPart"} {
			items, ok := obj[field].([]any)
			if !ok {
				continue
			}
			for _, rawItem := range items {
				it, ok := rawItem.(map[string]any)
				if !ok {
					continue
				}
				desc, _ := it["description"].(string)
				desc = strings.TrimSpace(desc)
				if desc == "" {
					continue
				}
				if u, _ := it["url"].(string); strings.Contains(u, "/models/") {
					slug := strings.Trim(u[strings.LastIndex(u, "/")+1:], "/")
					if k := normalizeBenchmarkKey(slug, false); k != "" {
						descByKey[k] = desc
					}
				}
				if name, _ := it["name"].(string); name != "" {
					if k := normalizeBenchmarkKey(name, false); k != "" {
						descByKey[k] = desc
					}
				}
			}
		}
	}

	out := map[string]ModelBenchmark{}
	tables := benchTableRe.FindAllStringSubmatch(raw, -1)
	if len(tables) == 0 {
		return out
	}
	rows := benchRowRe.FindAllStringSubmatch(tables[0][1], -1)
	for i := 1; i < len(rows); i++ {
		rowHTML := rows[i][1]
		cellMatches := benchCellRe.FindAllStringSubmatch(rowHTML, -1)
		if len(cellMatches) < 3 {
			continue
		}
		rawName := stripHTMLCell(cellMatches[0][1])
		baseName := cleanModelDisplayName(rawName)
		intel, _ := strconv.ParseFloat(strings.TrimSpace(stripHTMLCell(cellMatches[2][1])), 64)
		slug := ""
		if sm := benchSlugHrefRe.FindStringSubmatch(rowHTML); len(sm) == 2 {
			slug = sm[1]
		}
		desc := descByKey[normalizeBenchmarkKey(slug, false)]
		if desc == "" {
			desc = descByKey[normalizeBenchmarkKey(baseName, false)]
		}
		if intel <= 0 && desc == "" {
			continue
		}
		entry := ModelBenchmark{
			Name:         baseName,
			Intelligence: intel,
			Summary:      desc,
			Source:       "artificial-analysis",
		}
		for _, k := range []string{normalizeBenchmarkKey(slug, false), normalizeBenchmarkKey(baseName, false)} {
			if k == "" || strings.HasSuffix(k, "-free") {
				continue
			}
			prev := out[k]
			if entry.Intelligence > prev.Intelligence || (prev.Summary == "" && entry.Summary != "") {
				out[k] = mergeBenchmark(prev, entry)
			}
		}
	}
	return out
}

func parseCommandCodePlanPage(body []byte) (map[string]PlanModelAllowance, map[string]ModelBenchmark) {
	raw := string(body)
	tables := benchTableRe.FindAllStringSubmatch(raw, -1)
	if len(tables) == 0 {
		return nil, nil
	}

	// Collect per-model monthly credit allowances from subsequent pricing tables.
	creditsByKey := map[string]string{}
	for idx := 1; idx < len(tables); idx++ {
		rows := benchRowRe.FindAllStringSubmatch(tables[idx][1], -1)
		for i := 1; i < len(rows); i++ {
			cells := benchCellRe.FindAllStringSubmatch(rows[i][1], -1)
			if len(cells) < 6 {
				continue
			}
			credits := strings.TrimSpace(stripHTMLCell(cells[5][1]))
			if !strings.HasPrefix(credits, "$") {
				continue
			}
			k := normalizeBenchmarkKey(cleanModelDisplayName(stripHTMLCell(cells[0][1])), false)
			if k != "" {
				creditsByKey[k] = credits
			}
		}
	}

	allowances := map[string]PlanModelAllowance{}
	bench := map[string]ModelBenchmark{}
	rows := benchRowRe.FindAllStringSubmatch(tables[0][1], -1)
	for i := 1; i < len(rows); i++ {
		rowHTML := rows[i][1]
		cells := benchCellRe.FindAllStringSubmatch(rowHTML, -1)
		if len(cells) < 4 {
			continue
		}
		rawName := stripHTMLCell(cells[0][1])
		inputCol := stripHTMLCell(cells[3][1])
		isFree := strings.Contains(rawName, "Free") || strings.EqualFold(inputCol, "Free")
		baseName := cleanModelDisplayName(rawName)
		slug := ""
		if sm := benchSlugHrefRe.FindStringSubmatch(rowHTML); len(sm) == 2 {
			slug = sm[1]
		}
		kBase := normalizeBenchmarkKey(baseName, false)
		kSlug := normalizeBenchmarkKey(slug, true)
		mc := creditsByKey[kBase]
		if mc == "" && kSlug != "" {
			mc = creditsByKey[normalizeBenchmarkKey(slug, false)]
		}
		if mc == "" && isFree {
			mc = "Free"
		}
		item := PlanModelAllowance{
			Slug:           slug,
			Name:           baseName,
			Eligible:       true,
			MonthlyCredits: mc,
			Free:           isFree,
		}
		if kSlug != "" {
			allowances[kSlug] = item
		}
		if kBase != "" {
			if _, exists := allowances[kBase]; !exists || !isFree {
				paid := item
				if isFree && creditsByKey[kBase] != "" {
					paid.MonthlyCredits = creditsByKey[kBase]
					paid.Free = false
				}
				allowances[kBase] = paid
			}
		}

		if intel, err := strconv.ParseFloat(strings.TrimSpace(stripHTMLCell(cells[2][1])), 64); err == nil && intel > 0 && kBase != "" {
			bench[kBase] = ModelBenchmark{
				Name:         baseName,
				Intelligence: intel,
				Source:       "artificial-analysis",
			}
		}
	}
	return allowances, bench
}

func parseAAMirrorJSON(body []byte, isCoding bool) map[string]ModelBenchmark {
	var doc struct {
		Models []struct {
			Name  string  `json:"name"`
			Slug  string  `json:"slug"`
			Score float64 `json:"score"`
		} `json:"models"`
	}
	if json.Unmarshal(body, &doc) != nil {
		return nil
	}
	out := map[string]ModelBenchmark{}
	for _, m := range doc.Models {
		if m.Score <= 0 {
			continue
		}
		cleanName := strings.TrimSpace(benchParenRe.ReplaceAllString(m.Name, " "))
		entry := ModelBenchmark{
			Name:   cleanName,
			Source: "artificial-analysis",
		}
		if isCoding {
			entry.Coding = m.Score
		} else {
			entry.Intelligence = m.Score
		}
		for _, k := range []string{normalizeBenchmarkKey(m.Slug, false), normalizeBenchmarkKey(cleanName, false)} {
			if k == "" {
				continue
			}
			prev := out[k]
			if (!isCoding && entry.Intelligence > prev.Intelligence) || (isCoding && entry.Coding > prev.Coding) {
				out[k] = mergeBenchmark(prev, entry)
			}
		}
	}
	return out
}

func parseOfficialAAJSON(body []byte) map[string]ModelBenchmark {
	var doc struct {
		Data []struct {
			Name        string `json:"name"`
			Slug        string `json:"slug"`
			Evaluations struct {
				Intelligence float64 `json:"artificial_analysis_intelligence_index"`
				Coding       float64 `json:"artificial_analysis_coding_index"`
			} `json:"evaluations"`
		} `json:"data"`
	}
	if json.Unmarshal(body, &doc) != nil {
		return nil
	}
	out := map[string]ModelBenchmark{}
	for _, m := range doc.Data {
		if m.Evaluations.Intelligence <= 0 && m.Evaluations.Coding <= 0 {
			continue
		}
		entry := ModelBenchmark{
			Name:         strings.TrimSpace(m.Name),
			Intelligence: m.Evaluations.Intelligence,
			Coding:       m.Evaluations.Coding,
			Source:       "artificial-analysis-api",
		}
		for _, k := range []string{normalizeBenchmarkKey(m.Slug, false), normalizeBenchmarkKey(m.Name, false)} {
			if k != "" {
				out[k] = mergeBenchmark(out[k], entry)
			}
		}
	}
	return out
}
