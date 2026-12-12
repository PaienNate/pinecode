package project

import (
	"context"
	"path/filepath"
	"sync"
	"time"
)

const (
	defaultGitCacheTTL    = 2 * time.Second
	defaultGitConcurrency = 4
	maxGitCacheEntries    = 256
)

type gitCacheEntry struct {
	val       any
	expiresAt time.Time
	gen       uint64
}

type inflightCall struct {
	done chan struct{}
	val  any
	err  error
}

// GitCoordinator deduplicates concurrent Git queries for the same key
// (singleflight), bounds host git subprocess concurrency, and caches results
// for a short TTL with per-root generation invalidation.
type GitCoordinator struct {
	ttl time.Duration
	sem chan struct{}

	mu       sync.Mutex
	gen      uint64
	cache    map[string]gitCacheEntry
	inflight map[string]*inflightCall
}

// NewGitCoordinator creates a GitCoordinator with bounded concurrency and TTL.
func NewGitCoordinator(ttl time.Duration, maxConcurrent int) *GitCoordinator {
	if ttl <= 0 {
		ttl = defaultGitCacheTTL
	}
	if maxConcurrent <= 0 {
		maxConcurrent = defaultGitConcurrency
	}
	return &GitCoordinator{
		ttl:      ttl,
		sem:      make(chan struct{}, maxConcurrent),
		cache:    make(map[string]gitCacheEntry),
		inflight: make(map[string]*inflightCall),
	}
}

var defaultGitCoordinator = NewGitCoordinator(defaultGitCacheTTL, defaultGitConcurrency)

// InvalidateGitCache bumps the coordinator generation and drops cached git
// status/branch entries for root (or all entries when root is empty).
func InvalidateGitCache(root string) {
	defaultGitCoordinator.Invalidate(root)
}

// Invalidate clears cached entries and bumps the generation counter so any
// in-flight scan started prior to invalidation will not populate stale cache.
func (c *GitCoordinator) Invalidate(root string) {
	if c == nil {
		return
	}
	cleaned := ""
	if root != "" {
		cleaned = filepath.Clean(root)
	}
	c.mu.Lock()
	c.gen++
	if cleaned == "" {
		clear(c.cache)
	} else {
		for k := range c.cache {
			if k == cleaned || len(k) > len(cleaned) && k[:len(cleaned)] == cleaned {
				delete(c.cache, k)
			}
		}
	}
	c.mu.Unlock()
}

// Do executes fn under singleflight coalescing, bounded concurrency, and TTL
// caching. Errors are never cached.
func (c *GitCoordinator) Do(ctx context.Context, key string, fn func(context.Context) (any, error)) (any, error) {
	if c == nil {
		return fn(ctx)
	}
	now := time.Now()
	c.mu.Lock()
	if ent, ok := c.cache[key]; ok && ent.gen == c.gen && now.Before(ent.expiresAt) {
		c.mu.Unlock()
		return ent.val, nil
	}
	if call, ok := c.inflight[key]; ok {
		c.mu.Unlock()
		select {
		case <-call.done:
			return call.val, call.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	startGen := c.gen
	call := &inflightCall{done: make(chan struct{})}
	c.inflight[key] = call
	c.mu.Unlock()

	defer func() {
		c.mu.Lock()
		delete(c.inflight, key)
		c.mu.Unlock()
		close(call.done)
	}()

	select {
	case c.sem <- struct{}{}:
		defer func() { <-c.sem }()
	case <-ctx.Done():
		call.err = ctx.Err()
		return nil, call.err
	}

	val, err := fn(ctx)
	call.val = val
	call.err = err
	if err == nil {
		c.mu.Lock()
		if c.gen == startGen {
			if len(c.cache) >= maxGitCacheEntries {
				clear(c.cache)
			}
			c.cache[key] = gitCacheEntry{
				val:       val,
				expiresAt: time.Now().Add(c.ttl),
				gen:       startGen,
			}
		}
		c.mu.Unlock()
	}
	return val, err
}
