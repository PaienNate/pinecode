package mcp

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"time"
)

const (
	retryBackoffBase = int64(1000)
	retryBackoffMax  = int64(10000)
	coldStartBackoff = int64(2000)
	coldStartRetries = 6

	// savedCatalogTTL is how long a retained tool listing survives without a
	// fresh connection, matching the reference implementation's 30-day cache.
	savedCatalogTTL = 30 * 24 * time.Hour
	savedCatalogPre = "mcp/tools/"
)

// savedCatalog is one server's last successful listing, keyed by workspace and
// server with the declaration fingerprint inside so a config change misses it.
type savedCatalog struct {
	Fingerprint  string     `json:"fingerprint"`
	Updated      int64      `json:"updated"`
	Instructions string     `json:"instructions,omitempty"`
	Tools        []ToolInfo `json:"tools"`
}

// savedCatalogKey names one workspace's saved listing for one server.
func savedCatalogKey(workspace, server string) string {
	sum := sha256.Sum256([]byte(workspace + "\x00" + server))
	return savedCatalogPre + hex.EncodeToString(sum[:])
}

// nextRetry backs off a reconnect after a connection that had a catalog: 1s,
// 2s, 4s, ... capped at 10s.
func nextRetry(previous *Retry, now int64) *Retry {
	failures := 1
	if previous != nil {
		failures = previous.Attempt + 1
	}
	delay := retryBackoffBase
	for i := 1; i < failures && delay < retryBackoffMax; i++ {
		delay *= 2
	}
	if delay > retryBackoffMax {
		delay = retryBackoffMax
	}
	return &Retry{Attempt: failures, RetryAt: now + delay}
}

// nextColdStartRetry backs off a server that has never connected: 2s, 8s, 32s,
// 128s, 512s, 2048s and then stops retrying.
func nextColdStartRetry(previous *Retry, now int64) *Retry {
	failures := 1
	if previous != nil {
		failures = previous.Attempt + 1
	}
	if failures > coldStartRetries {
		return nil
	}
	delay := coldStartBackoff
	for i := 1; i < failures; i++ {
		delay *= 4
	}
	return &Retry{Attempt: failures, RetryAt: now + delay}
}

func encodeSavedCatalog(declaration Declaration, catalog *Catalog) ([]byte, error) {
	saved := savedCatalog{
		Fingerprint:  declaration.Fingerprint(),
		Updated:      time.Now().UnixMilli(),
		Instructions: catalog.Instructions,
		Tools:        catalog.Tools,
	}
	return json.Marshal(saved)
}

func decodeSavedCatalog(raw []byte, declaration Declaration) *Catalog {
	var saved savedCatalog
	if err := json.Unmarshal(raw, &saved); err != nil {
		return nil
	}
	if saved.Fingerprint != declaration.Fingerprint() {
		return nil
	}
	return &Catalog{Tools: saved.Tools, Instructions: saved.Instructions}
}
