package statistics

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"auth/internal/llm/models"
)

// ProviderStat summarizes rich performance, cache, reliability, and cost
// metrics for one provider over the queried period.
type ProviderStat struct {
	Name                string   `json:"name"`
	Calls               int64    `json:"calls"`
	SuccessCalls        int64    `json:"successCalls"`
	FailedCalls         int64    `json:"failedCalls"`
	SuccessRate         float64  `json:"successRate"`
	InputTokens         int64    `json:"inputTokens"`
	FreshInputTokens    int64    `json:"freshInputTokens"`
	OutputTokens        int64    `json:"outputTokens"`
	CachedTokens        int64    `json:"cachedTokens"`
	CacheCreationTokens int64    `json:"cacheCreationTokens"`
	TotalTokens         int64    `json:"totalTokens"`
	CostUSD             float64  `json:"costUsd"`
	AvgCostPerCall      float64  `json:"avgCostPerCall"`
	CacheHitRate        float64  `json:"cacheHitRate"`
	AvgDurationMS       *int64   `json:"avgDurationMs,omitempty"`
	MedianFirstTokenMS  *int64   `json:"medianFirstTokenMs,omitempty"`
	AvgSpeedTPS         *float64 `json:"avgSpeedTps,omitempty"`
}

// ModelStat summarizes rich performance, cache, reliability, and cost
// metrics for one model over the queried period.
type ModelStat struct {
	Name                string   `json:"name"`
	Calls               int64    `json:"calls"`
	SuccessCalls        int64    `json:"successCalls"`
	FailedCalls         int64    `json:"failedCalls"`
	SuccessRate         float64  `json:"successRate"`
	InputTokens         int64    `json:"inputTokens"`
	FreshInputTokens    int64    `json:"freshInputTokens"`
	OutputTokens        int64    `json:"outputTokens"`
	CachedTokens        int64    `json:"cachedTokens"`
	CacheCreationTokens int64    `json:"cacheCreationTokens"`
	TotalTokens         int64    `json:"totalTokens"`
	CostUSD             float64  `json:"costUsd"`
	AvgCostPerCall      float64  `json:"avgCostPerCall"`
	CacheHitRate        float64  `json:"cacheHitRate"`
	AvgDurationMS       *int64   `json:"avgDurationMs,omitempty"`
	MedianFirstTokenMS  *int64   `json:"medianFirstTokenMs,omitempty"`
	AvgSpeedTPS         *float64 `json:"avgSpeedTps,omitempty"`
}

// TodayProviderSpend summarizes today's spend for one provider.
type TodayProviderSpend struct {
	Provider string  `json:"provider"`
	CostUSD  float64 `json:"costUsd"`
	Calls    int64   `json:"calls"`
	Tokens   int64   `json:"tokens"`
}

// TodaySpend summarizes today's spend and volume in the requested timezone.
type TodaySpend struct {
	Date         string               `json:"date"`
	Timezone     string               `json:"timezone"`
	CostUSD      float64              `json:"costUsd"`
	Calls        int64                `json:"calls"`
	Requests     int64                `json:"requests"`
	TotalTokens  int64                `json:"totalTokens"`
	CacheHitRate float64              `json:"cacheHitRate"`
	ByProvider   []TodayProviderSpend `json:"byProvider"`
}

// RequestLog is one paginated LLM call record returned by GET /api/statistics/logs.
type RequestLog struct {
	ID                  string   `json:"id"`
	At                  string   `json:"at"`
	SessionID           string   `json:"sessionId,omitempty"`
	ProjectID           string   `json:"projectId,omitempty"`
	Source              string   `json:"source,omitempty"`
	Provider            string   `json:"provider,omitempty"`
	Model               string   `json:"model,omitempty"`
	Reasoning           string   `json:"reasoning,omitempty"`
	InputTokens         *int64   `json:"inputTokens"`
	FreshInputTokens    *int64   `json:"freshInputTokens"`
	OutputTokens        *int64   `json:"outputTokens"`
	CachedTokens        *int64   `json:"cachedTokens"`
	CacheCreationTokens *int64   `json:"cacheCreationTokens,omitempty"`
	CacheHitRate        *float64 `json:"cacheHitRate,omitempty"`
	CostUSD             *float64 `json:"costUsd"`
	InputCostUSD        *float64 `json:"inputCostUsd,omitempty"`
	OutputCostUSD       *float64 `json:"outputCostUsd,omitempty"`
	CacheReadCostUSD    *float64 `json:"cacheReadCostUsd,omitempty"`
	DurationMS          *int64   `json:"durationMs,omitempty"`
	FirstTokenMS        *int64   `json:"firstTokenMs,omitempty"`
	SpeedTPS            *float64 `json:"speedTps,omitempty"`
	StatusCode          int      `json:"statusCode"`
	ErrorMessage        string   `json:"errorMessage,omitempty"`
	IsStreaming         bool     `json:"isStreaming,omitempty"`
}

// LogFilter filters paginated request logs.
type LogFilter struct {
	Filter
	Status   string `json:"status"` // "", "ok", "error", or numeric HTTP status code e.g. "429"
	Page     int    `json:"page"`
	PageSize int    `json:"pageSize"`
}

// LogsPage is one page of request logs.
type LogsPage struct {
	Data     []RequestLog `json:"data"`
	Total    int          `json:"total"`
	Page     int          `json:"page"`
	PageSize int          `json:"pageSize"`
}

func eventSucceeded(e Event) bool {
	if e.ErrorMessage != "" {
		return false
	}
	if e.StatusCode >= 400 {
		return false
	}
	return true
}

func effectiveStatusCode(e Event) int {
	if e.StatusCode > 0 {
		return e.StatusCode
	}
	if e.ErrorMessage != "" {
		return 500
	}
	return 200
}

func eventFreshInput(e Event) *int64 {
	if e.Input == nil {
		return nil
	}
	fresh := *e.Input
	if e.Cached != nil {
		fresh -= *e.Cached
	}
	if e.CacheCreation != nil {
		fresh -= *e.CacheCreation
	}
	if fresh < 0 {
		fresh = 0
	}
	return Int(fresh)
}

func eventCacheHitRate(e Event) *float64 {
	if e.Input == nil || *e.Input <= 0 || e.Cached == nil {
		return nil
	}
	pct := math.Min(100, float64(*e.Cached)/float64(*e.Input)*100)
	return &pct
}

func eventGenerationMS(e Event) (int64, bool) {
	if e.DurationMS == nil || *e.DurationMS <= 0 {
		return 0, false
	}
	dur := *e.DurationMS
	if e.FirstTokenMS != nil && *e.FirstTokenMS > 0 && dur > *e.FirstTokenMS {
		return dur - *e.FirstTokenMS, true
	}
	return dur, true
}

func eventSpeedTPS(e Event) *float64 {
	if e.Output == nil || *e.Output <= 0 {
		return nil
	}
	genMS, ok := eventGenerationMS(e)
	if !ok || genMS <= 0 {
		return nil
	}
	tps := float64(*e.Output) / (float64(genMS) / 1000.0)
	if math.IsNaN(tps) || math.IsInf(tps, 0) || tps <= 0 {
		return nil
	}
	return &tps
}

func resolvePriceForEvent(e Event, prices map[string]Price) (Price, bool) {
	if p, ok := prices[e.Provider+"/"+e.Model]; ok {
		return p, true
	}
	if p, ok := prices[e.Model]; ok {
		return p, true
	}
	catalog, found := models.LookupPrice(e.Model)
	if !found {
		return Price{}, false
	}
	return Price{Input: catalog.Input, Output: catalog.Output, Cached: catalog.Cached}, true
}

func priceBreakdown(e Event, prices map[string]Price) (total, inputCost, outputCost, cacheReadCost *float64) {
	if e.Input == nil || e.Output == nil {
		return e.CostUSD, nil, nil, nil
	}
	p, ok := resolvePriceForEvent(e, prices)
	if !ok {
		return e.CostUSD, nil, nil, nil
	}
	cached := int64(0)
	if e.Cached != nil {
		cached = min(*e.Cached, *e.Input)
	}
	uncached := *e.Input - cached
	inC := float64(uncached) * p.Input / 1e6
	cacheC := float64(cached) * p.CachedRate() / 1e6
	outC := float64(*e.Output) * p.Output / 1e6
	tot := inC + cacheC + outC
	if e.CostUSD != nil {
		tot = *e.CostUSD
	}
	return &tot, &inC, &outC, &cacheC
}

type richStatAcc struct {
	name                string
	calls               int64
	successCalls        int64
	failedCalls         int64
	inputTokens         int64
	freshInputTokens    int64
	outputTokens        int64
	cachedTokens        int64
	cacheCreationTokens int64
	totalTokens         int64
	costUSD             float64
	durationSumMS       int64
	durationCount       int64
	firstTokensMS       []int64
	speedOutputTokens   int64
	speedGenMS          int64
}

func (a *richStatAcc) observe(e Event, cost *float64) {
	a.calls++
	ok := eventSucceeded(e)
	if ok {
		a.successCalls++
	} else {
		a.failedCalls++
	}
	if e.Input != nil {
		a.inputTokens += *e.Input
		a.totalTokens += *e.Input
		if fresh := eventFreshInput(e); fresh != nil {
			a.freshInputTokens += *fresh
		}
	}
	if e.Output != nil {
		a.outputTokens += *e.Output
		a.totalTokens += *e.Output
	}
	if e.Cached != nil {
		a.cachedTokens += *e.Cached
	}
	if e.CacheCreation != nil {
		a.cacheCreationTokens += *e.CacheCreation
	}
	if cost != nil {
		a.costUSD += *cost
	}
	if e.DurationMS != nil && *e.DurationMS > 0 {
		a.durationSumMS += *e.DurationMS
		a.durationCount++
	}
	if ok && e.FirstTokenMS != nil && *e.FirstTokenMS > 0 {
		a.firstTokensMS = append(a.firstTokensMS, *e.FirstTokenMS)
	}
	if ok && e.Output != nil && *e.Output >= 20 {
		if genMS, hasGen := eventGenerationMS(e); hasGen && genMS > 0 {
			a.speedOutputTokens += *e.Output
			a.speedGenMS += genMS
		}
	}
}

func medianInt64(vals []int64) *int64 {
	if len(vals) == 0 {
		return nil
	}
	cp := append([]int64(nil), vals...)
	sort.Slice(cp, func(i, j int) bool { return cp[i] < cp[j] })
	mid := len(cp) / 2
	if len(cp)%2 == 1 {
		return Int(cp[mid])
	}
	return Int((cp[mid-1] + cp[mid]) / 2)
}

func (a *richStatAcc) metrics() (successRate, cacheHitRate, avgCost float64, avgDurMS, medTTFT *int64, avgTPS *float64) {
	if a.calls > 0 {
		successRate = float64(a.successCalls) / float64(a.calls) * 100
		avgCost = a.costUSD / float64(a.calls)
	}
	if a.inputTokens > 0 && a.cachedTokens > 0 {
		cacheHitRate = math.Min(100, float64(a.cachedTokens)/float64(a.inputTokens)*100)
	}
	if a.durationCount > 0 {
		avgDurMS = Int(a.durationSumMS / a.durationCount)
	}
	medTTFT = medianInt64(a.firstTokensMS)
	if a.speedOutputTokens > 0 && a.speedGenMS > 0 {
		v := float64(a.speedOutputTokens) / (float64(a.speedGenMS) / 1000.0)
		avgTPS = &v
	}
	return
}

func (a *richStatAcc) toProviderStat() ProviderStat {
	sr, chr, avgC, avgD, medTTFT, avgTPS := a.metrics()
	return ProviderStat{
		Name:                a.name,
		Calls:               a.calls,
		SuccessCalls:        a.successCalls,
		FailedCalls:         a.failedCalls,
		SuccessRate:         sr,
		InputTokens:         a.inputTokens,
		FreshInputTokens:    a.freshInputTokens,
		OutputTokens:        a.outputTokens,
		CachedTokens:        a.cachedTokens,
		CacheCreationTokens: a.cacheCreationTokens,
		TotalTokens:         a.totalTokens,
		CostUSD:             a.costUSD,
		AvgCostPerCall:      avgC,
		CacheHitRate:        chr,
		AvgDurationMS:       avgD,
		MedianFirstTokenMS:  medTTFT,
		AvgSpeedTPS:         avgTPS,
	}
}

func (a *richStatAcc) toModelStat() ModelStat {
	sr, chr, avgC, avgD, medTTFT, avgTPS := a.metrics()
	return ModelStat{
		Name:                a.name,
		Calls:               a.calls,
		SuccessCalls:        a.successCalls,
		FailedCalls:         a.failedCalls,
		SuccessRate:         sr,
		InputTokens:         a.inputTokens,
		FreshInputTokens:    a.freshInputTokens,
		OutputTokens:        a.outputTokens,
		CachedTokens:        a.cachedTokens,
		CacheCreationTokens: a.cacheCreationTokens,
		TotalTokens:         a.totalTokens,
		CostUSD:             a.costUSD,
		AvgCostPerCall:      avgC,
		CacheHitRate:        chr,
		AvgDurationMS:       avgD,
		MedianFirstTokenMS:  medTTFT,
		AvgSpeedTPS:         avgTPS,
	}
}

// Today returns today's spend summary (total + per-provider) in timezone.
func (s *Store) Today(timezone string) (TodaySpend, error) {
	var out TodaySpend
	err := s.locked(func() error {
		st, err := s.settings()
		if err != nil {
			return err
		}
		tz := strings.TrimSpace(timezone)
		if tz == "" {
			tz = st.Timezone
		}
		if tz == "" {
			tz = "UTC"
		}
		loc, err := time.LoadLocation(tz)
		if err != nil {
			return fmt.Errorf("invalid timezone: %w", err)
		}
		now := time.Now()
		todayStr := now.In(loc).Format("2006-01-02")
		f := Filter{Timezone: loc.String(), From: todayStr, To: todayStr}
		low, up := f.window()
		events, err := s.events(st.Cutoff, low, up)
		if err != nil {
			return err
		}
		rep, err := Summarize(events, f, st.Prices, now)
		if err != nil {
			return err
		}
		out = TodaySpendFromReport(rep, todayStr)
		return nil
	})
	return out, err
}

// TodaySpendFromReport extracts a TodaySpend snapshot from a single-day Report.
func TodaySpendFromReport(rep Report, todayDate string) TodaySpend {
	out := TodaySpend{
		Date:         todayDate,
		Timezone:     rep.Timezone,
		Calls:        rep.Totals.Calls,
		Requests:     rep.Totals.Requests,
		CacheHitRate: rep.Totals.CacheHitRate,
		ByProvider:   make([]TodayProviderSpend, 0, len(rep.ProviderStats)),
	}
	if rep.Totals.CostUSD != nil {
		out.CostUSD = *rep.Totals.CostUSD
	}
	if rep.Totals.Total != nil {
		out.TotalTokens = *rep.Totals.Total
	}
	for _, p := range rep.ProviderStats {
		out.ByProvider = append(out.ByProvider, TodayProviderSpend{
			Provider: p.Name,
			CostUSD:  p.CostUSD,
			Calls:    p.Calls,
			Tokens:   p.TotalTokens,
		})
	}
	return out
}

// Logs returns paginated call-level request logs ordered newest-first.
func (s *Store) Logs(f LogFilter) (LogsPage, error) {
	if err := f.Validate(); err != nil {
		return LogsPage{Data: []RequestLog{}}, err
	}
	page := f.Page
	if page <= 0 {
		page = 1
	}
	pageSize := f.PageSize
	if pageSize <= 0 {
		pageSize = 25
	}
	if pageSize > 200 {
		pageSize = 200
	}

	statusFilter := strings.ToLower(strings.TrimSpace(f.Status))
	var wantStatusCode int
	if statusFilter != "" && statusFilter != "ok" && statusFilter != "error" {
		n, err := strconv.Atoi(statusFilter)
		if err != nil || n < 100 || n > 599 {
			return LogsPage{Data: []RequestLog{}}, fmt.Errorf("invalid status filter: %q", f.Status)
		}
		wantStatusCode = n
	}

	var result LogsPage
	err := s.locked(func() error {
		st, err := s.settings()
		if err != nil {
			return err
		}
		if f.Timezone == "" {
			f.Timezone = st.Timezone
		}
		loc, err := f.Location()
		if err != nil {
			return err
		}
		low, up := f.window()
		events, err := s.events(st.Cutoff, low, up)
		if err != nil {
			return err
		}
		latest := make(map[string]Event, len(events))
		for _, e := range events {
			if e.Kind != "call" {
				continue
			}
			key := e.Dataset + ":" + e.ID
			if old, ok := latest[key]; !ok || e.RecordedAt.After(old.RecordedAt) {
				latest[key] = e
			}
		}

		matched := make([]Event, 0, len(latest))
		for _, e := range latest {
			date := e.At.In(loc).Format("2006-01-02")
			if (f.From != "" && date < f.From) ||
				(f.To != "" && date > f.To) ||
				(f.Project != "" && e.Project != f.Project) ||
				(f.Provider != "" && e.Provider != f.Provider) ||
				(f.Model != "" && e.Model != f.Model) ||
				(f.Source != "" && e.Source != f.Source) {
				continue
			}
			switch {
			case statusFilter == "ok" && !eventSucceeded(e):
				continue
			case statusFilter == "error" && eventSucceeded(e):
				continue
			case wantStatusCode > 0 && effectiveStatusCode(e) != wantStatusCode:
				continue
			}
			matched = append(matched, e)
		}

		sort.Slice(matched, func(i, j int) bool {
			if matched[i].At.Equal(matched[j].At) {
				return matched[i].ID > matched[j].ID
			}
			return matched[i].At.After(matched[j].At)
		})

		total := len(matched)
		start := (page - 1) * pageSize
		if start > total {
			start = total
		}
		end := min(total, start+pageSize)
		slice := matched[start:end]

		rows := make([]RequestLog, 0, len(slice))
		for _, e := range slice {
			totCost, inCost, outCost, cacheCost := priceBreakdown(e, st.Prices)
			rows = append(rows, RequestLog{
				ID:                  e.ID,
				At:                  e.At.UTC().Format(time.RFC3339Nano),
				SessionID:           e.Session,
				ProjectID:           e.Project,
				Source:              e.Source,
				Provider:            e.Provider,
				Model:               e.Model,
				Reasoning:           e.Reasoning,
				InputTokens:         e.Input,
				FreshInputTokens:    eventFreshInput(e),
				OutputTokens:        e.Output,
				CachedTokens:        e.Cached,
				CacheCreationTokens: e.CacheCreation,
				CacheHitRate:        eventCacheHitRate(e),
				CostUSD:             totCost,
				InputCostUSD:        inCost,
				OutputCostUSD:       outCost,
				CacheReadCostUSD:    cacheCost,
				DurationMS:          e.DurationMS,
				FirstTokenMS:        e.FirstTokenMS,
				SpeedTPS:            eventSpeedTPS(e),
				StatusCode:          effectiveStatusCode(e),
				ErrorMessage:        e.ErrorMessage,
				IsStreaming:         e.IsStreaming,
			})
		}

		result = LogsPage{
			Data:     rows,
			Total:    total,
			Page:     page,
			PageSize: pageSize,
		}
		return nil
	})
	return result, err
}
