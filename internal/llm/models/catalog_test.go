package models

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

func resetStoreForTest(t *testing.T) {
	t.Helper()
	if err := ConfigureStore(filepath.Join(t.TempDir(), "models-catalog.json")); err != nil {
		t.Fatalf("ConfigureStore: %v", err)
	}
	t.Cleanup(func() {
		_ = ConfigureStore("")
	})
}

func TestLookupNormalizationAndExplicitTags(t *testing.T) {
	resetStoreForTest(t)

	cases := []struct {
		id       string
		wantWin  int
		wantOK   bool
		wantMult bool
	}{
		{"claude-opus-5-5", 1_000_000, true, true},
		{"claude-opus-5.5", 1_000_000, true, true},
		{"anthropic/claude-opus-5.5", 1_000_000, true, true},
		{"deepseek-v4-flash", 1_048_576, true, true},
		{"deepseek-v4.1-flash-Uncensored", 1_000_000, true, true},
		{"deepseek-v4.1-flash-uncensored", 1_000_000, true, true},
		{"openrouter/deepseek/deepseek-v4.1-flash:free", 1_000_000, true, true},
		{"claude-sonnet-4-5[1m]", 1_000_000, true, true},
		{"custom-private-256k", 256_000, true, false},
		{"totally-unknown-model", 0, false, false},
	}

	for _, tc := range cases {
		got, ok := Lookup(tc.id)
		if ok != tc.wantOK {
			t.Errorf("Lookup(%q) ok = %v, want %v (got=%+v)", tc.id, ok, tc.wantOK, got)
			continue
		}
		if !ok {
			continue
		}
		if got.ContextWindow != tc.wantWin {
			t.Errorf("Lookup(%q).ContextWindow = %d, want %d", tc.id, got.ContextWindow, tc.wantWin)
		}
		if got.Multimodal != tc.wantMult {
			t.Errorf("Lookup(%q).Multimodal = %v, want %v", tc.id, got.Multimodal, tc.wantMult)
		}
	}
}

func TestLookupSpecFullCapabilities(t *testing.T) {
	resetStoreForTest(t)

	ds, ok := LookupSpec("deepseek-v4-flash")
	if !ok {
		t.Fatal("missing deepseek-v4-flash in embedded models.dev catalog")
	}
	if ds.ContextWindow != 1_048_576 || ds.MaxTokens <= 0 || !ds.Multimodal || !ds.Reasoning || ds.Family == "" || ds.ReleaseDate == "" {
		t.Fatalf("unexpected deepseek-v4-flash spec: %+v", ds)
	}
	if ds.ToolCall == nil || !*ds.ToolCall {
		t.Fatalf("expected deepseek-v4-flash tool_call=true, got %+v", ds.ToolCall)
	}

	claude, ok := LookupSpec("claude-sonnet-4-6")
	if !ok {
		t.Fatal("missing claude-sonnet-4-6 in embedded models.dev catalog")
	}
	if claude.ContextWindow != 1_000_000 || !claude.Multimodal || !claude.Reasoning || claude.Price == nil || claude.Price.CacheWrite == nil {
		t.Fatalf("unexpected claude-sonnet-4-6 spec: %+v", claude)
	}
}

func TestEstimateFamilyHeuristics(t *testing.T) {
	resetStoreForTest(t)

	cases := []struct {
		id      string
		wantWin int
		wantOK  bool
	}{
		{"gemini-4-neon", 1_048_576, true},
		{"gemini-4-carbon", 1_048_576, true},
		{"gemini-4-hydrogen", 1_048_576, true},
		{"gemini-pro-orchestrator-neon", 1_048_576, true},
		{"hy4-flash-free", 1_000_000, true},
		{"grok-chat-fast", 256_000, true},
		{"google/gemini-2.5-pro", 1_048_576, true},
		{"unknown-vendor-model", 0, false},
	}

	for _, tc := range cases {
		got, ok := Estimate(tc.id)
		if ok != tc.wantOK {
			t.Errorf("Estimate(%q) ok = %v, want %v", tc.id, ok, tc.wantOK)
			continue
		}
		if ok && got.ContextWindow != tc.wantWin {
			t.Errorf("Estimate(%q).ContextWindow = %d, want %d", tc.id, got.ContextWindow, tc.wantWin)
		}
	}
}

func TestImportExportAndPersistence(t *testing.T) {
	cacheFile := filepath.Join(t.TempDir(), "models-catalog.json")
	if err := ConfigureStore(cacheFile); err != nil {
		t.Fatalf("ConfigureStore: %v", err)
	}
	t.Cleanup(func() { _ = ConfigureStore("") })

	// 1. Import raw models.dev/api.json with non-hardcoded providers (google, baidu, openrouter)
	rawModelsDev := []byte(`{
		"google": {
			"models": {
				"gemini-4-neon": {
					"limit": {"context": 1048576, "output": 65536},
					"modalities": {"input": ["text", "image"]},
					"cost": {"input": 1.25, "output": 10.0, "cache_read": 0.31}
				}
			}
		},
		"baidu": {
			"models": {
				"ernie-5.5-flash-preview": {
					"limit": {"context": 512000, "output": 32768},
					"modalities": {"input": ["text"]}
				}
			}
		},
		"openrouter": {
			"models": {
				"google/gemini-4-neon": {
					"limit": {"context": 500000, "output": 8192}
				},
				"baidu/ernie-extra": {
					"limit": {"context": 300000, "output": 16000}
				}
			}
		}
	}`)

	st, err := Import(rawModelsDev, "replace")
	if err != nil {
		t.Fatalf("Import models.dev: %v", err)
	}
	if st.Source != "imported" || st.OverrideCount < 3 {
		t.Fatalf("unexpected status after import: %+v", st)
	}

	// Official vendor (google: 1048576) must beat gateway (openrouter: 500000).
	lim, ok := Lookup("gemini-4-neon")
	if !ok || lim.ContextWindow != 1_048_576 || !lim.Multimodal {
		t.Fatalf("Lookup(gemini-4-neon) = %+v, %v", lim, ok)
	}
	// Bare suffix extracted from openrouter gateway key.
	lim2, ok := Lookup("ernie-extra")
	if !ok || lim2.ContextWindow != 300_000 {
		t.Fatalf("Lookup(ernie-extra) = %+v, %v", lim2, ok)
	}
	// Normalized price lookup hits synced price.
	price, ok := LookupPrice("google/gemini-4-neon-high")
	if !ok || price.Input != 1.25 || price.Output != 10.0 {
		t.Fatalf("LookupPrice = %+v, %v", price, ok)
	}

	// 2. Reload from disk cache and verify persistence.
	if err := ConfigureStore(cacheFile); err != nil {
		t.Fatalf("reload ConfigureStore: %v", err)
	}
	lim3, ok := Lookup("ernie-5.5-flash-preview")
	if !ok || lim3.ContextWindow != 512_000 {
		t.Fatalf("after reload Lookup(ernie-5.5-flash-preview) = %+v, %v", lim3, ok)
	}

	// 3. Export -> re-import CatalogDocument format (merge mode).
	exported := Export()
	if exported.Version != CatalogFormatVersion || len(exported.Models) < st.EmbeddedCount {
		t.Fatalf("unexpected export: version=%d count=%d", exported.Version, len(exported.Models))
	}
	customDoc, _ := json.Marshal(CatalogDocument{
		Version: 1,
		Models: map[string]CatalogModel{
			"my-lab-model": {ContextWindow: 777_000, MaxTokens: 16_000, Multimodal: true},
		},
	})
	if _, err := Import(customDoc, "merge"); err != nil {
		t.Fatalf("Import merge: %v", err)
	}
	if got, ok := Lookup("my-lab-model"); !ok || got.ContextWindow != 777_000 {
		t.Fatalf("Lookup(my-lab-model) = %+v, %v", got, ok)
	}
	// Prior imported model remains intact under merge.
	if got, ok := Lookup("ernie-5.5-flash-preview"); !ok || got.ContextWindow != 512_000 {
		t.Fatalf("merge lost prior model: %+v, %v", got, ok)
	}

	// 4. Reset reverts to embedded baseline.
	st, err = ResetCache()
	if err != nil {
		t.Fatalf("ResetCache: %v", err)
	}
	if st.Source != "embedded" || st.OverrideCount != 0 {
		t.Fatalf("unexpected status after reset: %+v", st)
	}
	if _, ok := Lookup("my-lab-model"); ok {
		t.Fatalf("expected my-lab-model gone after ResetCache")
	}
}

func TestSyncNowAndOfflineFallback(t *testing.T) {
	resetStoreForTest(t)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"baidu": {
				"models": {
					"ernie-5.5-flash-preview": {
						"limit": {"context": 384000, "output": 32768},
						"modalities": {"input": ["text", "image"]}
					}
				}
			}
		}`))
	}))
	defer srv.Close()

	st, err := SyncNow(context.Background(), srv.URL)
	if err != nil {
		t.Fatalf("SyncNow: %v", err)
	}
	if st.Source != "models.dev" || st.LastError != "" {
		t.Fatalf("unexpected status: %+v", st)
	}
	if got, ok := Lookup("ernie-5.5-flash-preview"); !ok || got.ContextWindow != 384_000 {
		t.Fatalf("Lookup after sync = %+v, %v", got, ok)
	}

	// Offline failure must preserve previously synced & embedded models.
	srv.Close()
	stFail, err := SyncNow(context.Background(), srv.URL)
	if err == nil {
		t.Fatalf("expected SyncNow error when server is down")
	}
	if stFail.LastError == "" {
		t.Fatalf("expected LastError recorded on failure")
	}
	if got, ok := Lookup("ernie-5.5-flash-preview"); !ok || got.ContextWindow != 384_000 {
		t.Fatalf("offline failure wiped cached catalog: %+v, %v", got, ok)
	}
	if got, ok := Lookup("claude-opus-5.5"); !ok || got.ContextWindow != 1_000_000 {
		t.Fatalf("offline failure broke embedded fallback: %+v, %v", got, ok)
	}
}
