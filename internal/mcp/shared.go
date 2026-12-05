package mcp

import (
	"context"
	"sync"
)

// The pool is process-wide, not per session: an editor's MCP server is expensive
// to start (a JVM takes seconds), several sessions of the same workspace want the
// same one, and the pool already keys its entries by directory. A per-session
// pool would start one server per conversation.

var (
	sharedOnce sync.Once
	shared     *Pool
)

// Shared returns the pool this process uses.
//
// It reads the operator's configuration once. Callers that need a pool of their
// own — a test — build one with New or the struct literal instead.
func Shared() *Pool {
	sharedOnce.Do(func() {
		shared = New(nil)
	})
	return shared
}

// Flush makes a directory's servers start, waiting a bounded moment for the ones
// that are handshaking.
//
// A turn calls this before it asks for its tools. It is the only connection
// between the agent loop and MCP, and it cannot fail: a server that does not come
// up costs a tool the model does not get, never a turn that does not run.
func Flush(ctx context.Context, dir string) {
	if dir == "" {
		return
	}
	Shared().Flush(ctx, dir)
}

// SetStore wires the machine-local state: the switches a workspace set and the
// declarations it approved. It is called once at boot, before any turn runs.
//
// The pool does not reach for a database itself, which is what keeps this package
// free of one: the edge that owns both supplies the store.
func SetStore(store Store) {
	Shared().store = store
}

// CloseShared stops every connection the process holds. It is for shutdown.
func CloseShared() {
	if shared == nil {
		return
	}
	shared.Close()
}
