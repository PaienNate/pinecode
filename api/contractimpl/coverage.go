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
