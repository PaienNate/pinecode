// Package kvstore defines a Redis-like key-value + TTL storage interface so
// internal packages (gateway, websearch, balance, auth throttling, UI state)
// can persist state across restarts without importing the database layer.
package kvstore

import (
	"errors"
	"time"
)

// ErrNotFound reports a key that does not exist or has expired.
var ErrNotFound = errors.New("kvstore: key not found")

// Store provides key-value storage with native per-key TTL expiration.
// Method names follow the Redis commands they mirror so the implementation can
// be swapped for a real Redis-backed store without touching callers.
type Store interface {
	// Get returns the value for key and true if it exists and has not expired.
	Get(key string) ([]byte, bool, error)
	// GetMany returns the values of existing, non-expired keys. Missing keys are omitted.
	GetMany(keys ...string) (map[string][]byte, error)
	// Set stores value under key with an optional TTL (ttl <= 0 means no expiration).
	Set(key string, value []byte, ttl time.Duration) error
	// SetMany stores every item, applying ttl (ttl <= 0 means no expiration) to all of them.
	SetMany(items map[string][]byte, ttl time.Duration) error
	// SetNX atomically creates key with value and optional TTL only if it does
	// not currently exist (or has expired). Returns true if created.
	SetNX(key string, value []byte, ttl time.Duration) (bool, error)
	// Exists reports whether key exists and has not expired.
	Exists(key string) (bool, error)
	// Expire sets a TTL for an existing key. It returns ErrNotFound when the key does not exist.
	Expire(key string, ttl time.Duration) error
	// TTL returns the remaining lifetime of key; 0 means the key has no expiration.
	// It returns ErrNotFound when the key does not exist.
	TTL(key string) (time.Duration, error)
	// Scan iterates over string keys matching the glob pattern, returning up to count keys and the
	// next cursor (0 when the scan is complete).
	Scan(cursor uint64, match string, count int) (keys []string, next uint64, err error)
	// Incr atomically increments an integer counter by delta and sets or
	// refreshes its TTL when ttl > 0. Returns the new value.
	Incr(key string, delta int, ttl time.Duration) (int, error)
	// GetInt reads an integer counter, returning (0, false, nil) if missing or expired.
	GetInt(key string) (int, bool, error)
	// Del removes one or more keys.
	Del(keys ...string) error
}
