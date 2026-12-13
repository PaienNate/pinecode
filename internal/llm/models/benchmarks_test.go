package models

import (
	"path/filepath"
	"testing"
)

func TestLookupBenchmarkCrossProviderNormalization(t *testing.T) {
	if err := ConfigureBenchmarksStore(filepath.Join(t.TempDir(), "benchmarks.json")); err != nil {
		t.Fatalf("ConfigureBenchmarksStore: %v", err)
	}
	t.Cleanup(func() { _ = ConfigureBenchmarksStore("") })

	cases := []struct {
		id     string
		name   string
		minInt float64
	}{
		{"gemini-4-neon", "Gemini 4 Neon", 55},
		{"gpt-6.1-sol", "GPT-6.1 Sol", 50},
		{"minimax/minimax-m4", "MiniMax M4", 40},
		{"deepseek-v4.1-flash-uncensored", "", 25},
		{"deepseek/deepseek-v4.1-flash", "DeepSeek V4.1 Flash (latest)", 25},
		{"claude-sonnet-5-5", "Claude Sonnet 5.5", 50},
		{"Qwen/Qwen4-Max", "Qwen 4 Max", 40},
	}

	for _, tc := range cases {
		b, ok := LookupBenchmark(tc.id, tc.name)
		if !ok {
			t.Errorf("LookupBenchmark(%q, %q) not found", tc.id, tc.name)
			continue
		}
		if b.Intelligence < tc.minInt {
			t.Errorf("LookupBenchmark(%q).Intelligence = %.1f, want >= %.1f", tc.id, b.Intelligence, tc.minInt)
		}
	}
}

func TestLookupPlanAllowanceCommandCodeGOAT(t *testing.T) {
	if err := ConfigureBenchmarksStore(filepath.Join(t.TempDir(), "benchmarks.json")); err != nil {
		t.Fatalf("ConfigureBenchmarksStore: %v", err)
	}
	t.Cleanup(func() { _ = ConfigureBenchmarksStore("") })

	a, ok := LookupPlanAllowance("commandcode", "goat", "deepseek/deepseek-v4.1-flash", "DeepSeek V4.1 Flash (latest)")
	if !ok || !a.Eligible || a.MonthlyCredits != "$100" {
		t.Fatalf("deepseek-v4.1-flash allowance = %+v (ok=%v), want eligible $100", a, ok)
	}

	freeItem, ok := LookupPlanAllowance("commandcode", "goat", "meta/muse-ember-1.1:free", "Muse Ember 1.1")
	if !ok || !freeItem.Eligible || !freeItem.Free {
		t.Fatalf("muse-ember-1.1:free allowance = %+v (ok=%v), want eligible free", freeItem, ok)
	}

	paidItem, ok := LookupPlanAllowance("commandcode", "goat", "meta/muse-ember-1.1", "Muse Ember 1.1")
	if !ok || !paidItem.Eligible || paidItem.Free {
		t.Fatalf("muse-ember-1.1 paid allowance = %+v (ok=%v), want eligible paid", paidItem, ok)
	}

	ineligible, ok := LookupPlanAllowance("commandcode", "goat", "claude-opus-5-5", "Claude Opus 5.5")
	if !ok || ineligible.Eligible {
		t.Fatalf("claude-opus-5-5 allowance = %+v (ok=%v), want eligible=false", ineligible, ok)
	}

	// Provider plan binding persists cleanly across store reload.
	cachePath := filepath.Join(t.TempDir(), "benchmarks-persist.json")
	if err := ConfigureBenchmarksStore(cachePath); err != nil {
		t.Fatalf("ConfigureBenchmarksStore persist: %v", err)
	}
	SetProviderPlan("prv_cc", "commandcode", "goat", "GOAT")
	if err := ConfigureBenchmarksStore(cachePath); err != nil {
		t.Fatalf("reload ConfigureBenchmarksStore: %v", err)
	}
	got, ok := ProviderPlan("prv_cc")
	if !ok || got.Vendor != "commandcode" || got.Plan != "goat" || got.PlanLabel != "GOAT" {
		t.Fatalf("reloaded ProviderPlan = %+v (ok=%v), want commandcode/goat/GOAT", got, ok)
	}
}

func TestListBenchmarksSortedAndDeduplicated(t *testing.T) {
	if err := ConfigureBenchmarksStore(filepath.Join(t.TempDir(), "benchmarks.json")); err != nil {
		t.Fatalf("ConfigureBenchmarksStore: %v", err)
	}
	t.Cleanup(func() { _ = ConfigureBenchmarksStore("") })

	entries, updatedAt := ListBenchmarks()
	if len(entries) < 10 {
		t.Fatalf("ListBenchmarks returned %d entries, want >= 10", len(entries))
	}
	if updatedAt <= 0 {
		t.Errorf("ListBenchmarks updatedAt = %d, want > 0", updatedAt)
	}

	seenNames := make(map[string]struct{}, len(entries))
	for i, item := range entries {
		if item.Key == "" || item.Name == "" {
			t.Errorf("entry[%d] missing key or name: %+v", i, item)
		}
		if item.Intelligence <= 0 {
			t.Errorf("entry[%d] (%s) Intelligence = %.1f, want > 0", i, item.Name, item.Intelligence)
		}
		if _, dup := seenNames[item.Name]; dup {
			t.Errorf("duplicate display name in leaderboard: %q", item.Name)
		}
		seenNames[item.Name] = struct{}{}
		if i > 0 && entries[i-1].Intelligence < item.Intelligence {
			t.Errorf("leaderboard not sorted descending at %d: %.1f < %.1f", i, entries[i-1].Intelligence, item.Intelligence)
		}
	}
}
