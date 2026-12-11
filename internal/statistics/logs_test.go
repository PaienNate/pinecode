package statistics

import (
	"context"
	"math"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestRecordCallWithMetricsLogsAndRichStats(t *testing.T) {
	dir := t.TempDir()
	store := New(dir)
	cachedRate := 0.25
	if err := store.UpdateSettings(func(st *Settings) error {
		st.Timezone = "UTC"
		st.Prices = map[string]Price{
			"gpt-5": {Input: 2.0, Output: 8.0, Cached: &cachedRate},
		}
		return nil
	}); err != nil {
		t.Fatalf("update settings: %v", err)
	}

	ctx, rec := Begin(context.Background(), store, Event{
		Session:  "ses_1",
		Project:  "prj_1",
		Provider: "dafeiyu",
		Model:    "gpt-5",
		Source:   "workbench",
		Requests: 1,
	}, func(err error) { t.Errorf("recorder error: %v", err) })
	if !HasRecorder(ctx) {
		t.Fatal("expected HasRecorder(ctx) to be true")
	}

	// Call 1: streaming success with cache hit, 1000 input (400 cached -> 600 fresh), 200 output, 500ms TTFT, 2500ms total -> 200 / 2.0s = 100 tok/s
	RecordCallWithMetrics(ctx, CallMetrics{
		Provider:     "dafeiyu",
		Model:        "gpt-5",
		Input:        Int(1000),
		Output:       Int(200),
		Cached:       Int(400),
		FirstTokenMS: Int(500),
		DurationMS:   Int(2500),
		StatusCode:   200,
		IsStreaming:  true,
	})
	time.Sleep(5 * time.Millisecond)

	// Call 2: failed 429 with long UTF-8 Chinese error message
	longErr := strings.Repeat("限流错误", 1500) // 6000 runes > 4096 cap
	RecordCallWithMetrics(ctx, CallMetrics{
		Provider:     "dafeiyu",
		Model:        "gpt-5",
		DurationMS:   Int(300),
		StatusCode:   429,
		ErrorMessage: longErr,
		IsStreaming:  true,
	})
	rec.Finish()

	// 1. Check Report + ProviderStats + ModelStats
	rep, _, err := store.Page(Filter{Timezone: "UTC"})
	if err != nil {
		t.Fatalf("Page failed: %v", err)
	}
	if rep.Totals.Calls != 2 || rep.Totals.SuccessCalls != 1 || rep.Totals.FailedCalls != 1 {
		t.Fatalf("unexpected call counts: %+v", rep.Totals)
	}
	if math.Abs(rep.Totals.SuccessRate-50.0) > 0.01 {
		t.Fatalf("successRate = %v, want 50", rep.Totals.SuccessRate)
	}
	if math.Abs(rep.Totals.CacheHitRate-40.0) > 0.01 {
		t.Fatalf("cacheHitRate = %v, want 40", rep.Totals.CacheHitRate)
	}
	if rep.Totals.FreshInput == nil || *rep.Totals.FreshInput != 600 {
		t.Fatalf("freshInput = %v, want 600", rep.Totals.FreshInput)
	}
	if rep.Totals.MedianFirstTokenMS == nil || *rep.Totals.MedianFirstTokenMS != 500 {
		t.Fatalf("medianFirstTokenMs = %v, want 500", rep.Totals.MedianFirstTokenMS)
	}
	if rep.Totals.AvgSpeedTPS == nil || math.Abs(*rep.Totals.AvgSpeedTPS-100.0) > 0.1 {
		t.Fatalf("avgSpeedTps = %v, want 100", rep.Totals.AvgSpeedTPS)
	}
	if len(rep.ProviderStats) != 1 || rep.ProviderStats[0].Name != "dafeiyu" || rep.ProviderStats[0].FailedCalls != 1 {
		t.Fatalf("unexpected providerStats: %+v", rep.ProviderStats)
	}
	if len(rep.ModelStats) != 1 || rep.ModelStats[0].Name != "gpt-5" || rep.ModelStats[0].FreshInputTokens != 600 {
		t.Fatalf("unexpected modelStats: %+v", rep.ModelStats)
	}

	// 2. Check TodaySpend
	today, err := store.Today("UTC")
	if err != nil {
		t.Fatalf("Today failed: %v", err)
	}
	// Expected cost: (600*2 + 400*0.25 + 200*8) / 1e6 = (1200 + 100 + 1600) / 1e6 = 0.0029
	if math.Abs(today.CostUSD-0.0029) > 1e-9 {
		t.Fatalf("today.CostUSD = %v, want 0.0029", today.CostUSD)
	}
	if len(today.ByProvider) != 1 || today.ByProvider[0].Provider != "dafeiyu" || today.ByProvider[0].Calls != 2 {
		t.Fatalf("unexpected today.ByProvider: %+v", today.ByProvider)
	}

	// 3. Check paginated Logs + filters
	allLogs, err := store.Logs(LogFilter{Filter: Filter{Timezone: "UTC"}, Page: 1, PageSize: 10})
	if err != nil {
		t.Fatalf("Logs failed: %v", err)
	}
	if allLogs.Total != 2 || len(allLogs.Data) != 2 {
		t.Fatalf("expected 2 logs, got total=%d len=%d", allLogs.Total, len(allLogs.Data))
	}
	// Newest first -> 429 log is index 0
	if allLogs.Data[0].StatusCode != http.StatusTooManyRequests || len([]rune(allLogs.Data[0].ErrorMessage)) != maxErrorMessageRunes {
		t.Fatalf("unexpected newest log: status=%d errRunes=%d", allLogs.Data[0].StatusCode, len([]rune(allLogs.Data[0].ErrorMessage)))
	}
	if allLogs.Data[1].StatusCode != http.StatusOK || allLogs.Data[1].SpeedTPS == nil || math.Abs(*allLogs.Data[1].SpeedTPS-100.0) > 0.1 {
		t.Fatalf("unexpected success log: %+v", allLogs.Data[1])
	}
	if allLogs.Data[1].InputCostUSD == nil || allLogs.Data[1].OutputCostUSD == nil || allLogs.Data[1].CacheReadCostUSD == nil {
		t.Fatalf("expected component cost breakdown on log: %+v", allLogs.Data[1])
	}

	errLogs, err := store.Logs(LogFilter{Filter: Filter{Timezone: "UTC"}, Status: "429", Page: 1, PageSize: 10})
	if err != nil || errLogs.Total != 1 || errLogs.Data[0].StatusCode != http.StatusTooManyRequests {
		t.Fatalf("expected 1 filtered 429 log, got %+v err=%v", errLogs, err)
	}
}
