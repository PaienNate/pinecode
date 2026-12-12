package web

import (
	"errors"
	"testing"
	"time"

	"auth/internal/host/kvstore"
)

func TestWebSearchCachePersistsSuccessesAcrossInstances(t *testing.T) {
	t.Parallel()

	store := kvstore.NewMemoryStore()

	c1 := &engineCache{entries: make(map[string]cacheEntry), kv: store}
	c1.put("k-ok", []Result{{Title: "PineCode", URL: "https://example.com"}}, nil, time.Minute)
	c1.put("k-err", nil, errors.New("temporary timeout"), time.Minute)

	// Fresh cache instance backed by the same KV store simulates a restart.
	c2 := &engineCache{entries: make(map[string]cacheEntry), kv: store}
	rows, err, ok := c2.get("k-ok")
	if !ok || err != nil || len(rows) != 1 || rows[0].Title != "PineCode" {
		t.Fatalf("hydrated search cache = (%+v, %v, %v)", rows, err, ok)
	}

	// Transient errors stay memory-only and must not stick across restarts.
	if _, _, foundErr := c2.get("k-err"); foundErr {
		t.Fatal("transient error unexpectedly persisted across restart")
	}
}
