package web

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"
	"sync"
	"time"

	"auth/internal/host/kvstore"
)

// cacheMaxEntries bounds the shared cache. Search answers are small and a
// session asks a bounded number of distinct questions, so the ceiling exists to
// keep a long-running serve process from growing without limit rather than to
// ration anything.
const (
	cacheMaxEntries   = 256
	webCacheKeyPrefix = "websearch:"
)

// engineCache remembers what one engine answered for one query. A model that
// reaches for the same search twice - the second call a page further down, or
// the same call after a detour - is common, and the engines here are public
// pages being read by a scraper: asking them twice for the same answer within
// a few minutes is both slower and worse manners than remembering the first.
//
// Failures are cached too, for a much shorter time: an engine serving a
// challenge page serves it to the next call as well, and re-asking inside one
// turn only adds latency. The short window is what lets a recovering engine be
// noticed quickly.
type engineCache struct {
	mu      sync.Mutex
	entries map[string]cacheEntry
	kv      kvstore.Store
}

type cacheEntry struct {
	rows    []Result
	err     error
	expires time.Time
}

type persistedSearchEntry struct {
	Rows      []Result  `json:"rows"`
	ExpiresAt time.Time `json:"expiresAt"`
}

var searchCache = &engineCache{entries: make(map[string]cacheEntry)}

// SetCacheStore injects a persistent KV/TTL store backing the shared WebSearch
// cache so successful answers survive restarts. Pass nil to revert to memory-only.
func SetCacheStore(store kvstore.Store) {
	searchCache.setStore(store)
}

func (c *engineCache) setStore(store kvstore.Store) {
	c.mu.Lock()
	c.kv = store
	c.mu.Unlock()
}

func persistentSearchKey(key string) string {
	digest := sha256.Sum256([]byte(key))
	return webCacheKeyPrefix + hex.EncodeToString(digest[:])
}

// Failures are remembered far more briefly than answers, and the two kinds of
// failure differently. A challenge page is sticky: the engine serves it to the
// next call too, so re-asking inside a turn only adds latency. A refused
// connection says much less, but an engine that is simply down otherwise costs
// a full per-engine timeout on every single search, which is the most common
// failure there is - so it is remembered for just long enough to spare one
// turn's worth of repeats.
const (
	blockedCacheTTL = 30 * time.Second
	errorCacheTTL   = 5 * time.Second
)

// cacheKey identifies one engine's answer to one query. Settings that change
// what an engine returns are part of it: two engines asked with different
// SearXNG instances or with and without a Brave key are not the same request.
func cacheKey(engine string, q Query, s Settings) string {
	var b strings.Builder
	b.WriteString(engine)
	b.WriteByte('\n')
	b.WriteString(strings.ToLower(strings.Join(strings.Fields(q.Text), " ")))
	b.WriteByte('\n')
	b.WriteString(strconv.Itoa(q.Page))
	b.WriteByte('\n')
	b.WriteString(strconv.Itoa(q.MaxResults))
	b.WriteByte('\n')
	b.WriteString(strings.ToLower(strings.TrimSpace(q.Site)))
	b.WriteByte('\n')
	b.WriteString(s.SearXNGURL)
	b.WriteByte('\n')
	for i, key := range s.secrets() {
		if strings.TrimSpace(key) == "" {
			continue
		}
		// A rotated credential must not inherit a cached authentication
		// failure. Store only its fingerprint, never the credential itself.
		b.WriteByte('\n')
		b.WriteString(strconv.Itoa(i))
		b.WriteByte(':')
		digest := sha256.Sum256([]byte(strings.TrimSpace(key)))
		b.WriteString(hex.EncodeToString(digest[:]))
	}
	return b.String()
}

// get returns a remembered answer when one is still fresh. The rows are copied
// out: the caller merges and rewrites them, and handing every caller the same
// backing array would let one search corrupt the next.
func loadPersistedSearch(store kvstore.Store, key string) ([]Result, time.Time, bool) {
	if store == nil {
		return nil, time.Time{}, false
	}
	raw, found, err := store.Get(persistentSearchKey(key))
	if err != nil || !found {
		return nil, time.Time{}, false
	}
	var saved persistedSearchEntry
	if unmarshalErr := json.Unmarshal(raw, &saved); unmarshalErr != nil {
		return nil, time.Time{}, false
	}
	if !saved.ExpiresAt.IsZero() && time.Now().After(saved.ExpiresAt) {
		return nil, time.Time{}, false
	}
	return saved.Rows, saved.ExpiresAt, true
}

func (c *engineCache) get(key string) ([]Result, error, bool) {
	c.mu.Lock()
	e, ok := c.entries[key]
	store := c.kv
	if ok {
		if time.Now().After(e.expires) {
			delete(c.entries, key)
		} else {
			rows := append([]Result(nil), e.rows...)
			err := e.err
			c.mu.Unlock()
			return rows, err, true
		}
	}
	c.mu.Unlock()

	rows, expiresAt, found := loadPersistedSearch(store, key)
	if !found {
		return nil, nil, false
	}
	c.mu.Lock()
	if len(c.entries) >= cacheMaxEntries {
		c.entries = make(map[string]cacheEntry, cacheMaxEntries)
	}
	c.entries[key] = cacheEntry{
		rows:    append([]Result(nil), rows...),
		expires: expiresAt,
	}
	c.mu.Unlock()
	return append([]Result(nil), rows...), nil, true
}

// put remembers one engine's answer, failures included but only briefly - see
// the TTL constants. A cancelled call never reaches here at all: what it says
// is about the turn that ended, not about the engine.
func (c *engineCache) put(key string, rows []Result, err error, ttl time.Duration) {
	if ttl <= 0 {
		return
	}
	if err != nil {
		limit := errorCacheTTL
		if _, isBlocked := asBlocked(err); isBlocked {
			limit = blockedCacheTTL
		}
		if ttl > limit {
			ttl = limit
		}
	}
	expires := time.Now().Add(ttl)
	c.mu.Lock()
	if len(c.entries) >= cacheMaxEntries {
		// Nothing here is worth an eviction policy: the entries expire on
		// their own, and dropping the whole map on overflow costs one extra
		// round of searches at worst.
		c.entries = make(map[string]cacheEntry, cacheMaxEntries)
	}
	c.entries[key] = cacheEntry{
		rows:    append([]Result(nil), rows...),
		err:     err,
		expires: expires,
	}
	store := c.kv
	c.mu.Unlock()

	// Persist only successful search answers across restarts so transient
	// network errors or challenge pages retry cleanly after a restart.
	if err == nil && store != nil {
		if raw, mErr := json.Marshal(persistedSearchEntry{
			Rows:      rows,
			ExpiresAt: expires,
		}); mErr == nil {
			_ = store.Set(persistentSearchKey(key), raw, ttl)
		}
	}
}

// reset empties the cache. Tests call it so one scenario cannot answer another.
func (c *engineCache) reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries = make(map[string]cacheEntry)
}

// CacheTTL is how long a good answer is remembered, from the settings.
func (s Settings) CacheTTL() time.Duration {
	if s.CacheTTLSeconds < 0 {
		return 0
	}
	if s.CacheTTLSeconds > 0 {
		return time.Duration(s.CacheTTLSeconds) * time.Second
	}
	return time.Duration(DefaultCacheTTLSeconds) * time.Second
}
