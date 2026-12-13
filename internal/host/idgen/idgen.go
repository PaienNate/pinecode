// Package idgen provides centralized, concurrency-safe monotonic ULID
// generators for business entity identifiers across PineCode.
//
// Security tokens, OAuth states, and external protocol IDs (such as Codex
// UUIDv4 or Obsidian 16-hex canvas nodes) must continue using dedicated
// cryptographic or protocol-specific generators.
package idgen

import (
	"crypto/rand"
	"fmt"
	"sync"
	"time"

	"github.com/oklog/ulid/v2"
)

var (
	ulidMu      sync.Mutex
	ulidEntropy = ulid.Monotonic(rand.Reader, 0)
)

// NewULID mints a concurrency-safe, lexicographically time-ascending ULID.
func NewULID() (string, error) {
	ulidMu.Lock()
	defer ulidMu.Unlock()
	id, err := ulid.New(ulid.Timestamp(time.Now()), ulidEntropy)
	if err != nil {
		return "", fmt.Errorf("generate ulid: %w", err)
	}
	return id.String(), nil
}

// NewPrefixedULID mints a prefixed ULID (for example "ses_<ULID>").
func NewPrefixedULID(prefix string) (string, error) {
	id, err := NewULID()
	if err != nil {
		return "", err
	}
	return prefix + id, nil
}

// ULID mints a ULID and falls back to timestamp-based entropy only if the
// OS cryptographic RNG unexpectedly fails.
func ULID() string {
	id, err := NewULID()
	if err != nil {
		return ulid.MustNew(ulid.Timestamp(time.Now()), nil).String()
	}
	return id
}

// PrefixedULID mints a prefixed ULID without returning an error.
func PrefixedULID(prefix string) string {
	return prefix + ULID()
}
