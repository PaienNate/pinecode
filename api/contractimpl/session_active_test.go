package contractimpl

import (
	"context"
	"errors"
	"testing"

	piagent "github.com/PaienNate/pineagent"

	"auth/api/contract"
	"auth/internal/core/prewalk"
)

func TestManualSelectionDisarmsLivePrewalk(t *testing.T) {
	r := newRunRegistry()
	c := prewalk.New(&prewalk.Arm{Target: piagent.ModelRef{ID: "automatic"}}, false)
	r.begin("running", nil, func() {}, c, 0)
	if err := r.selectModel("running", func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	c.Observe([]piagent.AgentMessage{piagent.ToolResultMessage{ToolName: "edit"}})
	if c.Ready() {
		t.Fatal("manual selection left the automatic handoff armed")
	}
}

func TestSelectionBeforeRunRegistrationInvalidatesCapturedEpoch(t *testing.T) {
	r := newRunRegistry()
	epoch := r.modelEpoch("session")
	if err := r.selectModel("session", func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	c := prewalk.New(&prewalk.Arm{Target: piagent.ModelRef{ID: "automatic"}}, false)
	run := r.begin("session", nil, func() {}, c, epoch)
	if run.prewalk.Armed() {
		t.Fatal("run registered a handoff based on a stale model selection")
	}
}

func TestManualSelectionFailureKeepsPrewalkArmed(t *testing.T) {
	r := newRunRegistry()
	c := prewalk.New(&prewalk.Arm{Target: piagent.ModelRef{ID: "automatic"}}, false)
	r.begin("running", nil, func() {}, c, 0)
	wantErr := errors.New("database unavailable")
	if err := r.selectModel("running", func() error { return wantErr }); !errors.Is(err, wantErr) {
		t.Fatalf("selectModel error = %v, want %v", err, wantErr)
	}
	c.Observe([]piagent.AgentMessage{piagent.ToolResultMessage{ToolName: "edit"}})
	if !c.Ready() {
		t.Fatal("failed manual selection disarmed the automatic handoff")
	}
}

func TestSelectModelDoesNotBlockFinishPrewalkDuringPersist(t *testing.T) {
	r := newRunRegistry()
	c := prewalk.New(&prewalk.Arm{Target: piagent.ModelRef{ID: "automatic"}}, false)
	run := r.begin("running", nil, func() {}, c, 0)

	inPersist := make(chan struct{})
	releasePersist := make(chan error, 1)
	selectDone := make(chan error, 1)
	go func() {
		selectDone <- r.selectModel("running", func() error {
			close(inPersist)
			return <-releasePersist
		})
	}()

	<-inPersist

	// While persist() is blocked on DB I/O, finishPrewalk must return promptly
	// without blocking and without firing the suspended handoff.
	finishDone := make(chan error, 1)
	go func() {
		finishDone <- run.finishPrewalk(
			[]piagent.AgentMessage{piagent.ToolResultMessage{ToolName: "edit"}},
			func(prewalk.Arm) error {
				t.Error("finishPrewalk persisted while manual selection was in flight")
				return nil
			},
			func(prewalk.Arm) {
				t.Error("finishPrewalk applied while manual selection was in flight")
			},
		)
	}()

	if err := <-finishDone; err != nil {
		t.Fatalf("finishPrewalk error: %v", err)
	}

	// If persist() fails, the suspended arm is restored and ready to fire.
	wantErr := errors.New("db write failed")
	releasePersist <- wantErr
	if err := <-selectDone; !errors.Is(err, wantErr) {
		t.Fatalf("selectModel error = %v, want %v", err, wantErr)
	}
	if !c.Ready() {
		t.Fatal("failed manual selection did not restore suspended prewalk arm")
	}
}

func TestActiveAnswersFromRunRegistry(t *testing.T) {
	r := newRunRegistry()
	run := New(Deps{Runs: r})
	r.begin("running", nil, func() {}, nil, 0)
	get := func() map[string]contract.JSONValue {
		t.Helper()
		v, err := run(context.Background(), "session.active", &contract.SessionActiveRequest{})
		if err != nil || v == nil {
			t.Fatalf("active: %v, %v", v, err)
		}
		return v.(*contract.SessionActiveResponse).Body.Data
	}
	if _, ok := get()["running"]; !ok {
		t.Fatal("missing active session")
	}
	r.end("running")
	if len(get()) != 0 {
		t.Fatal("stale active session")
	}
}
