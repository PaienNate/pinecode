package project

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestGitCoordinatorCoalescesCachesAndInvalidates(t *testing.T) {
	t.Parallel()

	coord := NewGitCoordinator(500*time.Millisecond, 2)
	var calls atomic.Int32

	var wg sync.WaitGroup
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			val, err := coord.Do(context.Background(), "/repo|branch", func(_ context.Context) (any, error) {
				calls.Add(1)
				time.Sleep(40 * time.Millisecond)
				return "main", nil
			})
			if err != nil || val != "main" {
				t.Errorf("unexpected result: val=%v err=%v", val, err)
			}
		}()
	}
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatalf("expected 1 coalesced execution, got %d", calls.Load())
	}

	// Subsequent call within TTL hits cache.
	if _, err := coord.Do(context.Background(), "/repo|branch", func(_ context.Context) (any, error) {
		calls.Add(1)
		return "main", nil
	}); err != nil {
		t.Fatalf("cached Do: %v", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("expected cache hit, got %d calls", calls.Load())
	}

	// Invalidate forces fresh execution.
	coord.Invalidate("/repo")
	if _, err := coord.Do(context.Background(), "/repo|branch", func(_ context.Context) (any, error) {
		calls.Add(1)
		return "dev", nil
	}); err != nil {
		t.Fatalf("post-invalidate Do: %v", err)
	}
	if calls.Load() != 2 {
		t.Fatalf("expected fresh execution after invalidate, got %d calls", calls.Load())
	}
}
