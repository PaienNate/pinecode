package balance

import (
	"auth/model"
	"auth/service/provider"
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestManagerCoalescesRefresh(t *testing.T) {
	m := NewManager()
	var calls atomic.Int32
	gate := make(chan struct{})
	m.query = func(context.Context, model.ProviderModel, provider.BalanceConfig) (Reading, error) {
		calls.Add(1)
		<-gate
		return Reading{Entries: []Entry{{Kind: "balance", Remaining: "5", Unit: "CNY"}}}, nil
	}
	row := model.ProviderModel{ID: "p", Enabled: true, APIKey: "k", BalanceConfig: `{"adapter":"deepseek"}`}
	if m.Snapshot(row).State != "unqueried" || calls.Load() != 0 {
		t.Fatal("snapshot fetched upstream")
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); m.Refresh(context.Background(), row) }()
	}
	for calls.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	close(gate)
	wg.Wait()
	if calls.Load() != 1 || m.Snapshot(row).State != "ready" {
		t.Fatal("refresh not coalesced", calls.Load())
	}
	row.APIKey = "new"
	if m.Snapshot(row).State != "unqueried" {
		t.Fatal("credential change kept cache")
	}
}
func TestManagerPacingAndStale(t *testing.T) {
	m := NewManager()
	now := time.Now()
	m.now = func() time.Time { return now }
	fail := false
	m.query = func(context.Context, model.ProviderModel, provider.BalanceConfig) (Reading, error) {
		if fail {
			return Reading{}, failure("unavailable")
		}
		return Reading{Entries: []Entry{{Kind: "balance", Remaining: "1"}}}, nil
	}
	row := model.ProviderModel{ID: "p", Enabled: true, BalanceConfig: `{"adapter":"deepseek"}`, APIKey: "k"}
	m.Refresh(context.Background(), row)
	fail = true
	now = now.Add(20 * time.Second)
	if s := m.Refresh(context.Background(), row); s.State != "stale" || len(s.Reading.Entries) != 1 {
		t.Fatal(s)
	}
	now = now.Add(11 * time.Minute)
	if s := m.Snapshot(row); s.State != "error" || len(s.Reading.Entries) != 0 {
		t.Fatal("stale never expires", s)
	}
	m.query = func(context.Context, model.ProviderModel, provider.BalanceConfig) (Reading, error) {
		return Reading{}, failure("unauthorized")
	}
	if s := m.Refresh(context.Background(), row); s.Error != "unauthorized" || len(s.Reading.Entries) != 0 {
		t.Fatal(s)
	}
}
func TestManagerInvalidateDuringRefresh(t *testing.T) {
	m := NewManager()
	started := make(chan struct{})
	release := make(chan struct{})
	m.query = func(context.Context, model.ProviderModel, provider.BalanceConfig) (Reading, error) {
		close(started)
		<-release
		return Reading{}, nil
	}
	row := model.ProviderModel{ID: "p", Enabled: true, BalanceConfig: `{"adapter":"deepseek"}`, APIKey: "k"}
	done := make(chan struct{})
	go func() { m.Refresh(context.Background(), row); close(done) }()
	<-started
	m.Invalidate("p")
	close(release)
	<-done
	if m.Snapshot(row).State != "unqueried" {
		t.Fatal("deleted cache resurrected")
	}
}
