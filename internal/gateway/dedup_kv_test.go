package gateway

import (
	"testing"

	"auth/internal/host/kvstore"
)

func TestDedupCachePersistsAcrossInstances(t *testing.T) {
	t.Parallel()

	store := kvstore.NewMemoryStore()

	first := newDedupCache()
	first.SetStore(store)
	if first.SeenOrMark("ch1:evt-1") {
		t.Fatal("first sight unexpectedly reported as duplicate")
	}
	if !first.SeenOrMark("ch1:evt-1") {
		t.Fatal("second sight was not deduplicated")
	}

	// A freshly constructed dedupCache backed by the same KV store simulates a restart.
	restarted := newDedupCache()
	restarted.SetStore(store)
	if !restarted.SeenOrMark("ch1:evt-1") {
		t.Fatal("dedup key did not survive restart via KV store")
	}
	if restarted.SeenOrMark("ch1:evt-2") {
		t.Fatal("unseen key reported as duplicate after restart")
	}
}
