package idgen

import (
	"strings"
	"sync"
	"testing"
)

func TestULIDMonotonicAndUniqueUnderConcurrency(t *testing.T) {
	t.Parallel()

	// Sequential monotonicity within the same millisecond.
	prev := ULID()
	for range 200 {
		cur := ULID()
		if cur <= prev {
			t.Fatalf("expected monotonic ascending ULID: prev=%q cur=%q", prev, cur)
		}
		if len(cur) != 26 {
			t.Fatalf("expected 26-char ULID, got %d (%q)", len(cur), cur)
		}
		prev = cur
	}

	// Prefixed helper.
	prefixed := PrefixedULID("ses_")
	if !strings.HasPrefix(prefixed, "ses_") || len(prefixed) != 30 {
		t.Fatalf("unexpected prefixed ULID: %q", prefixed)
	}

	// Concurrency safety under -race.
	const workers = 8
	const perWorker = 100
	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		seen = make(map[string]struct{}, workers*perWorker)
	)
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range perWorker {
				id, err := NewPrefixedULID("mem_")
				if err != nil {
					t.Errorf("NewPrefixedULID error: %v", err)
					return
				}
				mu.Lock()
				if _, dup := seen[id]; dup {
					t.Errorf("duplicate ULID generated: %q", id)
				}
				seen[id] = struct{}{}
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
}
