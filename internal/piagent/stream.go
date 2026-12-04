package piagent

import (
	"context"
	"errors"
	"io"
	"sync"
)

// This file is a port of pi-agent-core's stream-fn.ts.
//
// pi lets a host install the stream function its loops fall back to, so
// pi-agent-core never depends on a provider catalogue. The same seam is what
// keeps this package free of coddy: internal/piagentcoddy installs a function
// that streams through coddy's provider adapters, and the loop never learns
// which provider answered.

var (
	defaultStreamFnMu sync.RWMutex
	defaultStreamFn   StreamFn
)

// SetDefaultStreamFn installs the fallback a loop uses when it is called without
// one. Passing nil clears it.
func SetDefaultStreamFn(streamFn StreamFn) {
	defaultStreamFnMu.Lock()
	defer defaultStreamFnMu.Unlock()
	defaultStreamFn = streamFn
}

// DefaultStreamFn returns the installed fallback.
//
// A loop that was given no stream function and finds none installed cannot run:
// there would be no way to reach a model.
func DefaultStreamFn() StreamFn {
	defaultStreamFnMu.RLock()
	defer defaultStreamFnMu.RUnlock()
	return defaultStreamFn
}

// ErrNoStreamFn is what a run reports when nothing can stream a response.
var ErrNoStreamFn = errors.New("piagent: no stream function configured; pass one or call SetDefaultStreamFn")

// singleResponseStream answers a run with one finished message, which is what a
// fake stream function in a test or a replay uses.
type singleResponseStream struct {
	message AssistantMessage
	sent    bool
}

// NewSingleResponseStream builds a stream that yields one complete response.
func NewSingleResponseStream(message AssistantMessage) AssistantEventStream {
	return &singleResponseStream{message: message}
}

// Next yields the start, then the done event carrying the message.
func (s *singleResponseStream) Next() (AssistantStreamEvent, error) {
	if s.sent {
		return AssistantStreamEvent{}, io.EOF
	}
	s.sent = true
	return AssistantStreamEvent{Type: "done", Message: &s.message}, nil
}

// Close implements AssistantEventStream.
func (s *singleResponseStream) Close() error { return nil }

// ctxStreamFn adapts a StreamFn to a context-aware call used by the loop.
func ctxStreamFn(ctx context.Context, fn StreamFn, model ModelRef, messages []Message, opts StreamOptions) (AssistantEventStream, error) {
	if fn == nil {
		return nil, ErrNoStreamFn
	}
	return fn(ctx, model, messages, opts)
}
