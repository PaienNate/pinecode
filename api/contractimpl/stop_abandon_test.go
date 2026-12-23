package contractimpl

import (
	"context"
	"testing"
	"time"

	"github.com/thejerf/suture/v4"

	"auth/model"
)

// A Stop that lands on a turn whose tool is blocked — a mutex, a pipe read —
// cannot make the turn's own goroutine return, so its deferred end and release
// never run. abandonTurn is what frees the session anyway.
func TestAbandonTurnFreesStoppedSession(t *testing.T) {
	r := newRunRegistry()
	run := r.begin("ses_stop", nil, func() {}, nil, 0)
	if err := r.acquire(context.Background(), "ses_stop"); err != nil {
		t.Fatalf("acquire: %v", err)
	}
	r.mu.Lock()
	r.workers["ses_stop"] = true
	r.mu.Unlock()

	if got := r.abandonTurn("ses_stop"); got != nil {
		t.Fatal("abandoned a turn no Stop had marked")
	}
	if !r.interrupt("ses_stop", false) {
		t.Fatal("interrupt found no running turn")
	}
	if got := r.abandonTurn("ses_stop"); got != run {
		t.Fatalf("abandonTurn = %v, want the stopped turn", got)
	}
	if r.active("ses_stop") != nil {
		t.Error("run still published after abandon")
	}
	r.mu.Lock()
	_, worker := r.workers["ses_stop"]
	r.mu.Unlock()
	if worker {
		t.Error("admission worker still recorded after abandon")
	}
	// The gate is free, so the next prompt is not queued behind the dead turn.
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := r.acquire(ctx, "ses_stop"); err != nil {
		t.Fatalf("gate still held: %v", err)
	}
	r.release("ses_stop")
	if r.abandonTurn("ses_stop") != nil {
		t.Error("abandoned a turn that was already gone")
	}
}

// Closing a turn from outside writes the same record finishEarly writes, so a
// reload and a live reader both see the turn as interrupted.
func TestCloseInterruptedTurnWritesIdleMarker(t *testing.T) {
	db := newCompactionDB(t)
	closeInterruptedTurn(db, "ses_test")

	var entries []model.SessionEntryModel
	if err := db.Where("session_id = ? AND type = ?", "ses_test", "idle").Find(&entries).Error; err != nil {
		t.Fatalf("load entries: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("idle entries = %d, want 1", len(entries))
	}
	var stored model.SessionModel
	if err := db.First(&stored, "id = ?", "ses_test").Error; err != nil {
		t.Fatalf("load session: %v", err)
	}
	if stored.Outcome != "interrupted" {
		t.Errorf("outcome = %q, want interrupted", stored.Outcome)
	}
	if stored.TimeIdle == 0 {
		t.Error("time_idle was not written")
	}
}

// Abandoning a stopped turn also tears its drain subtree down, so the parked
// worker's context is cancelled along with the session being freed.
func TestAbandonTurnDetachesWorkerSubtree(t *testing.T) {
	root := suture.NewSimple("test-root")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	root.ServeBackground(ctx)

	runs := newRunRegistry()
	runs.sup = root
	run := runs.begin("ses_ab", nil, func() {}, nil, 0)
	if err := runs.acquire(context.Background(), "ses_ab"); err != nil {
		t.Fatalf("acquire: %v", err)
	}
	child := suture.NewSimple("session-turn-ses_ab")
	child.Add(turnService{name: "session-turn-ses_ab", fn: func(ctx context.Context) error {
		<-ctx.Done()
		return ctx.Err()
	}})
	runs.mu.Lock()
	runs.workers["ses_ab"] = true
	runs.workerSups["ses_ab"] = root.Add(child)
	runs.mu.Unlock()

	if !runs.interrupt("ses_ab", false) {
		t.Fatal("interrupt found no running turn")
	}
	if got := runs.abandonTurn("ses_ab"); got != run {
		t.Fatalf("abandonTurn = %v, want the stopped turn", got)
	}
	deadline := time.Now().Add(2 * time.Second)
	for len(root.Services()) != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("subtree still registered: %d services", len(root.Services()))
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// A late-unblocking abandoned turn must not delete a newer turn's published run
// or release the newer turn's session gate.
func TestAbandonedTurnLateExitDoesNotTouchNewTurn(t *testing.T) {
	runs := newRunRegistry()
	const id = "ses_late"

	oldRelease, err := runs.acquireGate(context.Background(), id)
	if err != nil {
		t.Fatalf("acquire old gate: %v", err)
	}
	oldRun := runs.begin(id, nil, func() {}, nil, 0)
	if !runs.interrupt(id, false) {
		t.Fatal("interrupt found no running turn")
	}
	if got := runs.abandonTurn(id); got != oldRun {
		t.Fatalf("abandonTurn = %v, want oldRun", got)
	}

	newRelease, err := runs.acquireGate(context.Background(), id)
	if err != nil {
		t.Fatalf("acquire new gate: %v", err)
	}
	defer newRelease()
	newRun := runs.begin(id, nil, func() {}, nil, 0)

	// Simulate the stuck old turn finally returning and running its defers.
	runs.endRun(id, oldRun)
	oldRelease()

	if got := runs.active(id); got != newRun {
		t.Fatalf("active run after old endRun = %v, want newRun", got)
	}
	if runs.tryAcquire(id) {
		t.Fatal("new turn's gate was released by old turn's deferred release")
	}
}
