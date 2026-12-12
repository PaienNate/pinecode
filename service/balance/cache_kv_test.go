package balance

import (
	"context"
	"testing"

	"auth/internal/host/kvstore"
	"auth/model"
	"auth/service/provider"
)

func TestBalanceCachePersistsAcrossManagers(t *testing.T) {
	t.Parallel()

	store := kvstore.NewMemoryStore()
	row := model.ProviderModel{
		ID:            "prov-1",
		Enabled:       true,
		APIKey:        "sk-test",
		BalanceConfig: `{"adapter":"deepseek"}`,
	}

	calls := 0
	m1 := NewManager()
	m1.SetCacheStore(store)
	m1.query = func(_ context.Context, _ model.ProviderModel, _ provider.BalanceConfig) (Reading, error) {
		calls++
		return Reading{Entries: []Entry{{Label: "CNY", Remaining: "42.00"}}}, nil
	}

	snap1 := m1.Refresh(context.Background(), row)
	if snap1.State != "ready" || calls != 1 {
		t.Fatalf("first Refresh = (%+v, calls=%d)", snap1, calls)
	}

	// Second Manager backed by the same KV store simulates a process restart.
	m2 := NewManager()
	m2.SetCacheStore(store)
	m2.query = func(_ context.Context, _ model.ProviderModel, _ provider.BalanceConfig) (Reading, error) {
		calls++
		return Reading{}, nil
	}

	snap2 := m2.Snapshot(row)
	if snap2.State != "ready" || len(snap2.Reading.Entries) != 1 || snap2.Reading.Entries[0].Remaining != "42.00" {
		t.Fatalf("hydrated Snapshot after restart = %+v", snap2)
	}
	// Refresh within NextRefreshAt must reuse the hydrated cache without calling upstream.
	snap3 := m2.Refresh(context.Background(), row)
	if snap3.State != "ready" || calls != 1 {
		t.Fatalf("expected Refresh to reuse hydrated cache, calls=%d snap=%+v", calls, snap3)
	}

	// Rotating credentials invalidates the cached identity automatically.
	rotated := row
	rotated.APIKey = "sk-rotated"
	if got := m2.Snapshot(rotated); got.State != "unqueried" {
		t.Fatalf("rotated credentials unexpectedly hit stale cache: %+v", got)
	}

	// Explicit Invalidate deletes from KV store too.
	m2.Invalidate(row.ID)
	m3 := NewManager()
	m3.SetCacheStore(store)
	if got := m3.Snapshot(row); got.State != "unqueried" {
		t.Fatalf("expected unqueried after Invalidate, got %+v", got)
	}
}
