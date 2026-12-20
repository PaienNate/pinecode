package contractimpl

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/thejerf/suture/v4"
)

// A panic in the drain used to be unrecoverable (bare goroutine) and would take
// the process down. Under the supervisor tree it is recovered, logged as
// EventServicePanic, and the service is restarted.
func TestTurnServicePanicIsRecoveredAndRestarted(t *testing.T) {
	var (
		panics atomic.Int32
		runs   atomic.Int32
	)
	root := suture.New("test-root", suture.Spec{
		EventHook: func(event suture.Event) {
			if _, ok := event.(suture.EventServicePanic); ok {
				panics.Add(1)
			}
		},
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	root.ServeBackground(ctx)

	done := make(chan struct{})
	root.Add(turnService{name: "turn", fn: func(context.Context) error {
		if runs.Add(1) == 1 {
			panic("boom")
		}
		close(done)
		return nil
	}})
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("service was not restarted after its panic")
	}
	if panics.Load() == 0 {
		t.Error("no EventServicePanic reported")
	}
}

// detachTurnWorker removes the session's drain subtree from the root tree and
// cancels its context, which is what wakes a drain parked on the gate after an
// abandoned turn.
func TestDetachTurnWorkerRemovesSubtree(t *testing.T) {
	root := suture.NewSimple("test-root")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	root.ServeBackground(ctx)

	runs := newRunRegistry()
	runs.sup = root
	stopped := make(chan struct{})
	child := suture.NewSimple("session-turn-ses_sub")
	child.Add(turnService{name: "session-turn-ses_sub", fn: func(ctx context.Context) error {
		<-ctx.Done()
		close(stopped)
		return ctx.Err()
	}})
	runs.mu.Lock()
	runs.workerSups["ses_sub"] = root.Add(child)
	runs.mu.Unlock()

	if got := len(root.Services()); got != 1 {
		t.Fatalf("root services = %d, want 1", got)
	}
	runs.detachTurnWorker("ses_sub")
	runs.mu.Lock()
	_, stillTracked := runs.workerSups["ses_sub"]
	runs.mu.Unlock()
	if stillTracked {
		t.Error("token still tracked after detach")
	}
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("subtree context was not cancelled")
	}
	deadline := time.Now().Add(2 * time.Second)
	for len(root.Services()) != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("subtree still registered: %d services", len(root.Services()))
		}
		time.Sleep(5 * time.Millisecond)
	}
}
