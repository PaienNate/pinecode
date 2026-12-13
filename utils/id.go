package utils

import "auth/internal/host/idgen"

// NewID returns a concurrency-safe monotonic ULID.
func NewID() string {
	return idgen.ULID()
}
