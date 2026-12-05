package contractimpl

import (
	"log"
	"sync"
)

// The contract declares far more operations than this dispatcher answers, and an
// unanswered one is deliberately served as the zero value of its response: the
// UI gets a well-shaped empty body instead of a 404 it cannot render.
//
// The cost of that decision is that a missing feature looks exactly like a
// working one that happens to have nothing to show. That is how "the stop button
// does nothing" and "there are no commands" stayed invisible: both answered 200.
// Recording the gap once per operation turns a silent hole into a line in the
// server log, which is where someone looking at a dead button will go.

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

	log.Printf("[contract] %q is declared but not implemented: answering with an empty body", operationID)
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
