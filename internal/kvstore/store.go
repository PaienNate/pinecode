// Package kvstore defines a minimal key-value + TTL storage interface so
// internal packages (gateway, websearch, balance, auth throttling) can persist
// ephemeral state across restarts without importing the database layer.
package kvstore

import "time"

// Store provides key-value storage with native per-key TTL expiration.
type Store interface {
	// Get returns the value for key and true if it exists and has not expired.
	Get(key string) ([]byte, bool, error)
	// Set stores value under key with an optional TTL (ttl <= 0 means no expiration).
	Set(key string, value []byte, ttl time.Duration) error
	// SetNX atomically creates key with value and optional TTL only if it does
	// not currently exist (or has expired). Returns true if created.
	SetNX(key string, value []byte, ttl time.Duration) (bool, error)
	// Incr atomically increments an integer counter by delta and sets or
	// refreshes its TTL when ttl > 0. Returns the new value.
	Incr(key string, delta int, ttl time.Duration) (int, error)
	// GetInt reads an integer counter, returning (0, false, nil) if missing or expired.
	GetInt(key string) (int, bool, error)
	// Del removes one or more keys.
	Del(keys ...string) error
}
