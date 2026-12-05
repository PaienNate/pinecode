package contractimpl

import (
	"log"
	"sync"
)

// Keep one diagnostic per unsupported operation rather than flooding the server log.
var (
	unimplementedMu   sync.Mutex
	unimplementedSeen = map[string]struct{}{}
)

// reportUnimplemented logs an operation the contract declares but this
// dispatcher does not answer, once per operation.
func reportUnimplemented(operationID string) {
	if operationID == "" {
		return
	}

	unimplementedMu.Lock()
	defer unimplementedMu.Unlock()

	if _, seen := unimplementedSeen[operationID]; seen {
		return
	}
	unimplementedSeen[operationID] = struct{}{}

	log.Printf("[contract] %q is declared but not implemented: returning 501", operationID)
}

// unimplementedOperations reports what has been asked for and not answered, for
// a test or a health check that wants the list rather than the log.
func unimplementedOperations() []string {
	unimplementedMu.Lock()
	defer unimplementedMu.Unlock()

	out := make([]string, 0, len(unimplementedSeen))
	for operationID := range unimplementedSeen {
		out = append(out, operationID)
	}
	return out
}
