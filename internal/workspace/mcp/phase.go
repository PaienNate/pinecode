package mcp

import "fmt"

// This file is the lifecycle of one server, as data.
//
// Every change is a pure function of (current phase, transition): no clock, no
// I/O, no goroutine. The pool owns the effects and calls Advance to record what
// happened, which is what lets the whole lifecycle be tested without a process.
//
// The phases are a sealed set of types rather than a struct with a kind field,
// so a combination that means nothing — a disabled server holding tools, an idle
// one holding a retry — cannot be built at all. Those combinations are exactly
// the ones a boolean-per-condition version produces by accident, and they are
// what makes a status screen lie.

// Phase is where one server is in its lifecycle.
type Phase interface {
	// phase is unexported so only this package can add a phase, which is what
	// keeps the switch in Advance exhaustive.
	phase()
}

// Starting is an attempt under way.
type Starting struct {
	// Started is when the attempt began, in Unix milliseconds: the startup
	// grace window is measured from it, not from now.
	Started int64
	// Settled is closed when the attempt finishes, either way. A turn waiting
	// for tools waits on this, or on its own deadline, whichever comes first.
	Settled chan struct{}
	// Retained is what the last successful connection offered, when there was one.
	Retained *Catalog
	// Retry is the backoff of a retry scheduled from an earlier failure.
	Retry *Retry
}

// Idle is connected, or ready to connect on the next call.
type Idle struct {
	// Retained is what the last connection offered.
	Retained *Catalog
}

// Disabled is a server the reader switched off. It holds no tools: a row that is
// off must not answer a call.
type Disabled struct{}

// NeedsAuth is a remote server that refused the credentials we have. It keeps
// its tools, because the fix is a login, not a code change.
type NeedsAuth struct {
	// Error is what the server said, for the reader.
	Error string
	// Retained is what the last connection offered.
	Retained *Catalog
}

// Failed is a server that could not be reached or broke.
type Failed struct {
	// Error is what went wrong, for the reader.
	Error string
	// Retained is what the last connection offered. A failed server that still
	// has tools is reported as failed and still serves them; a consumer must not
	// read "failed" as "no tools".
	Retained *Catalog
	// Retry is the scheduled retry, nil when none is.
	Retry *Retry
}

func (Starting) phase()  {}
func (Idle) phase()      {}
func (Disabled) phase()  {}
func (NeedsAuth) phase() {}
func (Failed) phase()    {}

// Retry is the backoff before the next attempt.
type Retry struct {
	// Attempt counts attempts so far, from 1.
	Attempt int
	// RetryAt is when the next attempt is due, in Unix milliseconds.
	RetryAt int64
}

// Transition is what happened to a server.
//
// Like Phase it is sealed, so Advance has no default case that quietly does
// nothing: a new kind of event has to be handled here.
type Transition interface {
	transition()
}

// Connecting records that an attempt began.
type Connecting struct {
	// Started is when the attempt began, in Unix milliseconds.
	Started int64
	// Settled is closed when the attempt finishes.
	Settled chan struct{}
}

// Settled records that the attempt finished and the server is up.
type Settled struct{}

// Retain records the catalog a connection produced, or keeps the one already
// held when the argument is nil.
type Retain struct {
	Catalog *Catalog
}

// Reset records that the connection is gone and holds nothing.
type Reset struct{}

// Disable records that the reader switched the server off.
type Disable struct{}

// RequireAuth records that the server refused the credentials we have.
type RequireAuth struct {
	Error string
}

// Fail records that the server could not be reached, or stopped.
type Fail struct {
	Error string
	Retry *Retry
}

func (Connecting) transition()  {}
func (Settled) transition()     {}
func (Retain) transition()      {}
func (Reset) transition()       {}
func (Disable) transition()     {}
func (RequireAuth) transition() {}
func (Fail) transition()        {}

// Advance returns the phase after one transition.
func Advance(current Phase, transition Transition) Phase {
	switch event := transition.(type) {
	case Connecting:
		// A server already starting keeps the window and the latch it began
		// with: measuring a second attempt from now would extend the grace
		// forever under a reconnect loop.
		if _, ok := current.(Starting); ok {
			return current
		}
		return Starting{Started: event.Started, Settled: event.Settled, Retained: RetainedOf(current), Retry: RetryOf(current)}

	case Settled:
		if _, ok := current.(Starting); !ok {
			return current
		}
		return Idle{Retained: RetainedOf(current)}

	case Retain:
		catalog := event.Catalog
		if catalog == nil {
			catalog = RetainedOf(current)
		}
		switch typed := current.(type) {
		case Disabled:
			// A disabled server holds nothing; keeping tools would let a call
			// through a row the reader turned off.
			return current
		case Starting:
			return Starting{Started: typed.Started, Settled: typed.Settled, Retained: catalog, Retry: typed.Retry}
		case Idle:
			return Idle{Retained: catalog}
		case NeedsAuth:
			return NeedsAuth{Error: typed.Error, Retained: catalog}
		case Failed:
			return Failed{Error: typed.Error, Retained: catalog, Retry: typed.Retry}
		default:
			return current
		}

	case Reset:
		if _, ok := current.(Disabled); ok {
			return current
		}
		return Idle{}

	case Disable:
		return Disabled{}

	case RequireAuth:
		return NeedsAuth{Error: event.Error, Retained: RetainedOf(current)}

	case Fail:
		return Failed{Error: event.Error, Retained: RetainedOf(current), Retry: event.Retry}

	default:
		return current
	}
}

// StartingOf returns the attempt under way, if there is one.
func StartingOf(phase Phase) *Starting {
	if starting, ok := phase.(Starting); ok {
		return &starting
	}
	return nil
}

// RetainedOf returns the tools still usable, if any.
//
// A disabled server never has any: that asymmetry is the point of modelling the
// phases as types.
func RetainedOf(phase Phase) *Catalog {
	switch typed := phase.(type) {
	case Starting:
		return typed.Retained
	case Idle:
		return typed.Retained
	case NeedsAuth:
		return typed.Retained
	case Failed:
		return typed.Retained
	case Disabled:
		return nil
	default:
		return nil
	}
}

// RetryOf returns the scheduled retry, if any.
func RetryOf(phase Phase) *Retry {
	switch typed := phase.(type) {
	case Starting:
		return typed.Retry
	case Failed:
		return typed.Retry
	default:
		return nil
	}
}

// IsDisabled reports whether the reader switched this server off.
func IsDisabled(phase Phase) bool {
	_, ok := phase.(Disabled)
	return ok
}

// Status names, in the contract's vocabulary, what a screen shows.
const (
	StatusConnected = "connected"
	StatusPending   = "pending"
	StatusDisabled  = "disabled"
	StatusNeedsAuth = "needs_auth"
	StatusFailed    = "failed"
)

// Status is one server's state as the contract reports it.
type Status struct {
	// Status is one of the Status* constants.
	Status string
	// Error explains failed and needs_auth, and is empty otherwise.
	Error string
}

// StatusOf reads a phase as a status.
//
// connected is whether a live session exists right now. Only an idle server can
// be connected: a failed one with retained tools stays failed, which is the
// distinction a consumer needs to tell "call it, it will revive" from "there is
// nothing there".
func StatusOf(phase Phase, connected bool) Status {
	switch typed := phase.(type) {
	case Idle:
		if connected {
			return Status{Status: StatusConnected}
		}
		// An enabled server waiting for its connection is pending, never
		// disabled: only an explicit Disable (or config `disabled: true`) is off.
		return Status{Status: StatusPending}
	case Starting:
		return Status{Status: StatusPending}
	case Disabled:
		return Status{Status: StatusDisabled}
	case NeedsAuth:
		return Status{Status: StatusNeedsAuth, Error: typed.Error}
	case Failed:
		return Status{Status: StatusFailed, Error: typed.Error}
	default:
		return Status{Status: StatusDisabled}
	}
}

// Unavailable explains to the model why a tool call could not be made.
//
// It is a sentence rather than a status code because it lands in the transcript:
// the model reads it and decides what to do, and a reader scrolling back sees
// which server was at fault.
func Unavailable(server string, phase Phase) string {
	switch typed := phase.(type) {
	case Failed:
		if typed.Retry != nil {
			return fmt.Sprintf("MCP server %q lost its connection: %s. It reconnects on the next call; try again shortly.", server, typed.Error)
		}
		return fmt.Sprintf("MCP server %q is not connected: %s.", server, typed.Error)
	case NeedsAuth:
		return fmt.Sprintf("MCP server %q needs a sign-in: %s.", server, typed.Error)
	case Disabled:
		return fmt.Sprintf("MCP server %q is switched off.", server)
	default:
		return fmt.Sprintf("MCP server %q is not available right now.", server)
	}
}
