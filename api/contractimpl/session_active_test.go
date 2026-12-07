package contractimpl

import (
	"context"
	"errors"
	"testing"

	"auth/api/contract"
	"auth/internal/piagent"
	"auth/internal/prewalk"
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
