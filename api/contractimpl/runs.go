package contractimpl

import (
	"context"
	"errors"
	"sync"
	"time"

	"auth/internal/piagent"
)

// errSessionBusy is the answer to a prompt that raced another one for the same
// session and lost: the caller should retry once the running turn settles.
var errSessionBusy = errors.New("session is already running a turn")

// runRegistry owns the live turn of every session.
//
// A turn outlives the request that started it in one respect only: another
// request has to be able to stop it. pi's Agent already knows how to abort (it
// cancels the run context), but the agent instance is local to the handler, so
// nobody else can reach it. Registering the agent for as long as its turn runs
// is what turns `Abort` from a private detail into the `session.interrupt`
// operation the composer calls when the reader presses Stop.
//
// One turn per session is a rule, not a preference: two turns on one transcript
// replay the same log, append their answers twice and interleave their events.
// `acquire` enforces it; the gate is released when the turn settles.
type runRegistry struct {
	mu    sync.Mutex
	runs  map[string]*sessionRun
	gates map[string]chan struct{}
}

// sessionRun is the handle a second request needs to stop the first.
type sessionRun struct {
	agent *piagent.Agent
	// cancel ends the turn's context, which is what stops the provider stream.
	cancel context.CancelFunc
	// aborted records that Stop was pressed, so the turn reports `interrupted`
	// rather than `failed`: pi swallows the run error and only leaves the abort
	// on the last message, which is not enough to tell a crash from a Stop.
	aborted bool
	started time.Time
}

func newRunRegistry() *runRegistry {
	return &runRegistry{
		runs:  map[string]*sessionRun{},
		gates: map[string]chan struct{}{},
	}
}

// acquire takes the session's turn slot, waiting for a running turn to settle.
//
// The wait honours the caller's context so a request the reader already
// abandoned does not start a turn minutes later.
func (r *runRegistry) acquire(ctx context.Context, sessionID string) error {
	gate := r.gateFor(sessionID)
	select {
	case gate <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// release frees the session's turn slot.
func (r *runRegistry) release(sessionID string) {
	gate := r.gateFor(sessionID)
	select {
	case <-gate:
	default:
	}
}

func (r *runRegistry) gateFor(sessionID string) chan struct{} {
	r.mu.Lock()
	defer r.mu.Unlock()

	gate, ok := r.gates[sessionID]
	if !ok {
		gate = make(chan struct{}, 1)
		r.gates[sessionID] = gate
	}
	return gate
}

// begin publishes the turn's agent as the one Stop can reach.
func (r *runRegistry) begin(sessionID string, agent *piagent.Agent, cancel context.CancelFunc) *sessionRun {
	run := &sessionRun{agent: agent, cancel: cancel, started: time.Now()}

	r.mu.Lock()
	r.runs[sessionID] = run
	r.mu.Unlock()

	return run
}

// end removes the turn once it has settled.
func (r *runRegistry) end(sessionID string) {
	r.mu.Lock()
	delete(r.runs, sessionID)
	r.mu.Unlock()
}

// active reports the session's running turn, if any. The inbox uses it to hand
// a prompt arriving mid-turn to pi's steer or follow-up queue instead of
// starting a second turn.
func (r *runRegistry) active(sessionID string) *sessionRun {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.runs[sessionID]
}

// interrupt stops the session's running turn and reports whether there was one.
//
// A repeated Stop finds the turn already stopping and reports false, which is
// what the composer needs to leave the reader's prompt alone: only a Stop that
// really interrupted may take the prompt back.
func (r *runRegistry) interrupt(sessionID string) bool {
	run := r.active(sessionID)
	if run == nil {
		return false
	}

	run.abort()
	return true
}

// aborted reports whether Stop ended this turn.
func (run *sessionRun) abort() {
	run.cancel()
	run.agent.Abort()

	registryMu.Lock()
	run.aborted = true
	registryMu.Unlock()
}

// wasAborted reports whether Stop ended this turn.
func (run *sessionRun) wasAborted() bool {
	registryMu.Lock()
	defer registryMu.Unlock()

	return run.aborted
}

// registryMu guards the per-run flag. The registry's own mutex is held for map
// access only, so a Stop that arrives while a turn is publishing an event can
// still mark it.
var registryMu sync.Mutex
