package contractimpl

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	piagent "github.com/PaienNate/pineagent"
	"github.com/thejerf/suture/v4"

	"auth/api/contract"
	"auth/internal/core/prewalk"
)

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
	shells     map[string]*shellExecution
	watches    *fileWatches
	workspace  sync.Mutex
	admissions sync.Mutex
	workers    map[string]bool
	// workerSups holds the child supervisor of each session's prompt drain.
	workerSups map[string]suture.ServiceToken
	// sup is the root supervision tree the drain subtrees hang under; nil when
	// the caller built Deps without one (tests), which falls back to a plain
	// goroutine with its own recover.
	sup *suture.Supervisor
	// After Stop, a new admission can reopen the drain. Until then a queue stays parked.
	afterStop       map[string]string
	mu              sync.Mutex
	runs            map[string]*sessionRun
	gates           map[string]chan struct{}
	modelSelections map[string]*modelSelection
	prewalkSessions map[string]*prewalkSessionState
	startupClaimed  bool
}

// sessionRun is the handle a second request needs to stop the first.
type sessionRun struct {
	agent *piagent.Agent
	// handoffMu serializes a prewalk transition with a manual model selection.
	handoffMu sync.Mutex
	prewalk   *prewalk.Coordinator
	// cancel ends the turn's context, which is what stops the provider stream.
	cancel context.CancelFunc
	// aborted records that Stop was pressed, so the turn reports `interrupted`
	// rather than `failed`: pi swallows the run error and only leaves the abort
	// on the last message, which is not enough to tell a crash from a Stop.
	aborted atomic.Bool
	// steerCh is signalled whenever a mid-turn steering prompt is admitted to
	// the session inbox so ACP agents supporting native steering can pick it up
	// immediately without waiting for the turn to settle.
	steerCh chan struct{}
	// steerMu guards steerWait, a close-and-replace broadcast channel so one or
	// more concurrent foreground shell tools all wake up and promote to
	// background when a user steer arrives mid-turn.
	steerMu   sync.Mutex
	steerWait chan struct{}
	started   time.Time
	// turnMu guards activeTurn so concurrent HTTP transcript reads can snapshot
	// the in-flight assistant message without racing the streaming goroutine.
	turnMu     sync.Mutex
	activeTurn *streamTurn
}

func (run *sessionRun) setActiveTurn(turn *streamTurn) {
	if run == nil {
		return
	}
	run.turnMu.Lock()
	run.activeTurn = turn
	run.turnMu.Unlock()
}

func (run *sessionRun) assistantSnapshot() *contract.SessionMessageAssistant {
	if run == nil {
		return nil
	}
	run.turnMu.Lock()
	turn := run.activeTurn
	run.turnMu.Unlock()
	if turn == nil {
		return nil
	}
	return turn.snapshot()
}

func (run *sessionRun) notifySteer() {
	if run == nil {
		return
	}
	if run.steerCh != nil {
		select {
		case run.steerCh <- struct{}{}:
		default:
		}
	}
	run.steerMu.Lock()
	if run.steerWait != nil {
		close(run.steerWait)
		run.steerWait = make(chan struct{})
	}
	run.steerMu.Unlock()
}

// steerSignal returns a channel that closes as soon as a mid-turn steer
// arrives after this call.
func (run *sessionRun) steerSignal() <-chan struct{} {
	if run == nil {
		return nil
	}
	run.steerMu.Lock()
	defer run.steerMu.Unlock()
	if run.steerWait == nil {
		run.steerWait = make(chan struct{})
	}
	return run.steerWait
}

// finishPrewalk hands a fired prewalk arm to persist, then to apply, under the
// session's handoff lock so a manual model selection cannot interleave with the
// turn's own handoff. Both callbacks run while that lock is held and must not
// call back into the session run: a nested handoff would wait for the lock it
// already holds.
func (run *sessionRun) finishPrewalk(results []piagent.AgentMessage, persist func(prewalk.Arm) error, apply func(prewalk.Arm)) error {
	run.handoffMu.Lock()
	defer run.handoffMu.Unlock()
	if run.prewalk == nil {
		return nil
	}
	run.prewalk.Observe(results)
	arm, ok := run.prewalk.Fire()
	if !ok {
		return nil
	}
	if err := persist(arm); err != nil {
		return err
	}
	run.prewalk.Complete()
	apply(arm)
	return nil
}

func newRunRegistry() *runRegistry {
	return &runRegistry{
		shells:  make(map[string]*shellExecution),
		watches: &fileWatches{leases: make(map[watchedPath]watchLease)},
		workers: map[string]bool{}, workerSups: map[string]suture.ServiceToken{}, afterStop: map[string]string{},
		runs:            map[string]*sessionRun{},
		gates:           map[string]chan struct{}{},
		modelSelections: map[string]*modelSelection{},
		prewalkSessions: map[string]*prewalkSessionState{},
	}
}

func (r *runRegistry) prewalkState(sessionID string) *prewalkSessionState {
	r.mu.Lock()
	defer r.mu.Unlock()
	state := r.prewalkSessions[sessionID]
	if state == nil {
		state = &prewalkSessionState{warned: make(map[string]bool)}
		r.prewalkSessions[sessionID] = state
	}
	return state
}

func (r *runRegistry) forgetPrewalk(sessionID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.prewalkSessions, sessionID)
}

// forgetSession removes all per-session runtime maps when a session is deleted.
func (r *runRegistry) forgetSession(sessionID string) {
	r.mu.Lock()
	delete(r.prewalkSessions, sessionID)
	delete(r.modelSelections, sessionID)
	delete(r.afterStop, sessionID)
	delete(r.gates, sessionID)
	r.mu.Unlock()
	r.detachTurnWorker(sessionID)
}

// detachTurnWorker removes a session's drain subtree from the root supervisor
// and forgets its token. Removing cancels the subtree's context, which is what
// wakes a drain still parked on the gate after its turn was abandoned.
func (r *runRegistry) detachTurnWorker(sessionID string) {
	r.mu.Lock()
	token, ok := r.workerSups[sessionID]
	delete(r.workerSups, sessionID)
	sup := r.sup
	r.mu.Unlock()
	if ok && sup != nil {
		_ = sup.Remove(token)
	}
}

// claimStartupPrewalk returns true for the first session that claims startup
// prewalk flags; subsequent sessions (including /new) follow saved config.
func (r *runRegistry) claimStartupPrewalk() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.startupClaimed {
		return false
	}
	r.startupClaimed = true
	return true
}

// acquireGate takes the session's turn slot and returns a release function
// bound to that specific gate instance, so abandoning a stuck turn and
// replacing the session's gate never lets the late-settling goroutine release a
// newer turn's slot.
func (r *runRegistry) acquireGate(ctx context.Context, sessionID string) (func(), error) {
	gate := r.gateFor(sessionID)
	select {
	case gate <- struct{}{}:
		var once sync.Once
		return func() {
			once.Do(func() {
				select {
				case <-gate:
				default:
				}
			})
		}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// acquire takes the session's turn slot, waiting for a running turn to settle.
//
// The wait honours the caller's context so a request the reader already
// abandoned does not start a turn minutes later.
func (r *runRegistry) acquire(ctx context.Context, sessionID string) error {
	_, err := r.acquireGate(ctx, sessionID)
	return err
}

// tryAcquire attempts to take the session's turn slot without blocking.
func (r *runRegistry) tryAcquire(sessionID string) bool {
	gate := r.gateFor(sessionID)
	select {
	case gate <- struct{}{}:
		return true
	default:
		return false
	}
}

// release frees the session's turn slot without re-creating a forgotten gate.
func (r *runRegistry) release(sessionID string) {
	r.mu.Lock()
	gate, ok := r.gates[sessionID]
	r.mu.Unlock()
	if !ok {
		return
	}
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

// modelSelection orders model persistence against run publication for one session.
// persistMu serializes concurrent manual model switches without blocking
// finishPrewalk or begin on database I/O.
type modelSelection struct {
	persistMu sync.Mutex
	mu        sync.Mutex
	epoch     uint64
}

func (r *runRegistry) selectionFor(sessionID string) *modelSelection {
	r.mu.Lock()
	defer r.mu.Unlock()
	selection := r.modelSelections[sessionID]
	if selection == nil {
		selection = &modelSelection{}
		r.modelSelections[sessionID] = selection
	}
	return selection
}

func (r *runRegistry) modelEpoch(sessionID string) uint64 {
	selection := r.selectionFor(sessionID)
	selection.mu.Lock()
	defer selection.mu.Unlock()
	return selection.epoch
}

// begin publishes the turn's agent as the one Stop can reach.
func (r *runRegistry) begin(sessionID string, agent *piagent.Agent, cancel context.CancelFunc, coordinator *prewalk.Coordinator, expectedEpoch uint64) *sessionRun {
	selection := r.selectionFor(sessionID)
	selection.mu.Lock()
	defer selection.mu.Unlock()
	run := &sessionRun{
		agent:     agent,
		cancel:    cancel,
		started:   time.Now(),
		prewalk:   coordinator,
		steerCh:   make(chan struct{}, 1),
		steerWait: make(chan struct{}),
	}
	if selection.epoch != expectedEpoch && coordinator != nil {
		if arm, ok := coordinator.Arm(); ok {
			coordinator.Disarm()
			publishPrewalkDisarmed(sessionID, arm, "manual_selection")
		} else {
			coordinator.Disarm()
		}
	}
	r.mu.Lock()
	r.runs[sessionID] = run
	r.mu.Unlock()
	return run
}

// attach wires the constructed agent and prewalk coordinator onto an already
// published run (registered early so Stop works during pre-prompt compaction).
func (r *runRegistry) attach(sessionID string, run *sessionRun, agent *piagent.Agent, coordinator *prewalk.Coordinator, expectedEpoch uint64) {
	if run == nil {
		return
	}
	selection := r.selectionFor(sessionID)
	selection.mu.Lock()
	if selection.epoch != expectedEpoch && coordinator != nil {
		if arm, ok := coordinator.Arm(); ok {
			coordinator.Disarm()
			publishPrewalkDisarmed(sessionID, arm, "manual_selection")
		} else {
			coordinator.Disarm()
		}
	}
	run.handoffMu.Lock()
	run.prewalk = coordinator
	run.handoffMu.Unlock()
	selection.mu.Unlock()

	r.mu.Lock()
	run.agent = agent
	aborted := run.aborted.Load()
	r.mu.Unlock()
	if aborted && agent != nil {
		agent.Abort()
	}
}

// end removes the turn once it has settled.
func (r *runRegistry) end(sessionID string) {
	r.endRun(sessionID, nil)
}

// endRun removes the turn only if it is still the published run for sessionID,
// so a stuck turn that unblocks after abandonTurn never clears a newer turn.
func (r *runRegistry) endRun(sessionID string, run *sessionRun) {
	r.mu.Lock()
	if run == nil || r.runs[sessionID] == run {
		delete(r.runs, sessionID)
	}
	r.mu.Unlock()
}

// abandonTurn forgets a turn Stop marked but that never settled: its published
// run, its admission worker, and the session's gate.
//
// A turn blocked in a wait cancellation cannot reach (a mutex, a pipe read) never
// returns, so its deferred end and release never run; without this the session
// stays busy for good and every later prompt queues behind a turn nobody can
// stop. Only the caller that took the run out writes the closing record, so the
// turn's own settle and this one never both close it.
func (r *runRegistry) abandonTurn(sessionID string) *sessionRun {
	r.mu.Lock()
	run := r.runs[sessionID]
	if run == nil || !run.wasAborted() {
		r.mu.Unlock()
		return nil
	}
	delete(r.runs, sessionID)
	delete(r.workers, sessionID)
	// Replace the gate with a fresh channel instead of draining the stuck
	// turn's gate in place, so if the stuck goroutine unblocks later its
	// deferred release only drains its own orphaned channel.
	r.gates[sessionID] = make(chan struct{}, 1)
	r.mu.Unlock()
	r.detachTurnWorker(sessionID)
	return run
}

// active reports the session's running turn, if any. The inbox uses it to hand
// a prompt arriving mid-turn to pi's steer or follow-up queue instead of
// starting a second turn.
func (r *runRegistry) active(sessionID string) *sessionRun {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.runs[sessionID]
}

// activeAssistantSnapshot returns a point-in-time contract projection of the
// session's in-flight assistant message, or nil if no turn is streaming.
func (r *runRegistry) activeAssistantSnapshot(sessionID string) *contract.SessionMessageAssistant {
	if r == nil {
		return nil
	}
	run := r.active(sessionID)
	if run == nil {
		return nil
	}
	return run.assistantSnapshot()
}

func (r *runRegistry) firstActiveSessionID() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	for sid := range r.runs {
		return sid
	}
	return ""
}

func (r *runRegistry) selectModel(sessionID string, persist func() error) error {
	selection := r.selectionFor(sessionID)
	selection.persistMu.Lock()
	defer selection.persistMu.Unlock()

	var (
		run      *sessionRun
		savedArm prewalk.Arm
		hadArm   bool
	)
	selection.mu.Lock()
	run = r.active(sessionID)
	if run != nil {
		run.handoffMu.Lock()
		if run.prewalk != nil {
			if arm, ok := run.prewalk.Arm(); ok {
				savedArm = arm
				hadArm = true
			}
			run.prewalk.Disarm()
		}
		run.handoffMu.Unlock()
	}
	selection.mu.Unlock()

	if err := persist(); err != nil {
		if hadArm && run != nil {
			run.handoffMu.Lock()
			if run.prewalk != nil {
				run.prewalk.Rearm(savedArm)
			}
			run.handoffMu.Unlock()
		}
		return err
	}

	var lateArm prewalk.Arm
	var hadLateArm bool
	selection.mu.Lock()
	selection.epoch++
	if current := r.active(sessionID); current != nil && current != run {
		current.handoffMu.Lock()
		if current.prewalk != nil {
			if arm, ok := current.prewalk.Arm(); ok {
				lateArm = arm
				hadLateArm = true
			}
			current.prewalk.Disarm()
		}
		current.handoffMu.Unlock()
	}
	selection.mu.Unlock()

	if hadArm {
		publishPrewalkDisarmed(sessionID, savedArm, "manual_selection")
	}
	if hadLateArm {
		publishPrewalkDisarmed(sessionID, lateArm, "manual_selection")
	}
	r.releasePrewalkHandoff(sessionID)
	return nil
}

// releasePrewalkHandoff drops any pending auto-restore receipt and any pending
// manual arm when the user explicitly selects a model or thinking level.
func (r *runRegistry) releasePrewalkHandoff(sessionID string) {
	state := r.prewalkState(sessionID)
	state.mu.Lock()
	var dropped *prewalk.Arm
	if state.manualArm != nil {
		arm := *state.manualArm
		dropped = &arm
		state.manualArm = nil
	}
	state.handoff = nil
	state.mu.Unlock()
	if dropped != nil {
		publishPrewalkDisarmed(sessionID, *dropped, "manual_selection")
	}
}

// interrupt stops the session's running turn and reports whether there was one.
//
// A repeated Stop finds the turn already stopping and reports false, which is
// what the composer needs to leave the reader's prompt alone: only a Stop that
// really interrupted may take the prompt back.
func (r *runRegistry) interrupt(sessionID string, resume bool) bool {
	r.mu.Lock()
	run := r.runs[sessionID]
	var shellCancels []context.CancelFunc
	for _, sh := range r.shells {
		if sh != nil && sh.sessionID == sessionID && sh.info.Status == "running" && sh.cancel != nil {
			shellCancels = append(shellCancels, sh.cancel)
		}
	}
	runInterrupted := run != nil && run.aborted.CompareAndSwap(false, true)
	if !runInterrupted && len(shellCancels) == 0 {
		r.mu.Unlock()
		return false
	}
	var cancelFn context.CancelFunc
	var agentRef *piagent.Agent
	if runInterrupted {
		r.afterStop[sessionID] = "paused"
		if resume {
			r.afterStop[sessionID] = "steer"
		}
		cancelFn = run.cancel
		agentRef = run.agent
	}
	r.mu.Unlock()
	for _, cancel := range shellCancels {
		cancel()
	}
	if runInterrupted {
		if cancelFn != nil {
			cancelFn()
		}
		if agentRef != nil {
			agentRef.Abort()
		}
	}
	return true
}

func (run *sessionRun) wasAborted() bool { return run.aborted.Load() }

func (r *runRegistry) reach(id, requested string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if run := r.runs[id]; run != nil && run.wasAborted() {
		return "paused"
	}
	if reach := r.afterStop[id]; reach != "" {
		return reach
	}
	return requested
}

func (r *runRegistry) snapshot() map[string]contract.JSONValue {
	r.mu.Lock()
	defer r.mu.Unlock()
	active := make(map[string]contract.JSONValue, len(r.runs))
	for id := range r.runs {
		active[id] = contract.JSONValue{Value: map[string]string{"type": "running"}}
	}
	return active
}

func (r *runRegistry) runtimeCounts() (activeSessions, runningShells, activeWorkers int) {
	if r == nil {
		return 0, 0, 0
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	activeSessions = len(r.runs)
	activeWorkers = len(r.workers)
	for _, sh := range r.shells {
		if sh != nil && sh.info.Status == "running" {
			runningShells++
		}
	}
	return activeSessions, runningShells, activeWorkers
}
