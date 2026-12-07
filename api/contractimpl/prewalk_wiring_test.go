package contractimpl

import (
	"errors"
	"testing"

	"auth/internal/piagent"
	"auth/internal/prewalk"
)

func TestApplyPrewalkHandoffDoesNotTransitionWhenPersistenceFails(t *testing.T) {
	arm := prewalk.Arm{Target: piagent.ModelRef{ID: "cheap"}}
	var pending *prewalk.Arm
	called := false
	wantErr := errors.New("database unavailable")
	err := applyPrewalkHandoff(arm, func() error { return wantErr }, func(piagent.ModelRef) { called = true }, &pending)
	if !errors.Is(err, wantErr) {
		t.Fatalf("error = %v, want %v", err, wantErr)
	}
	if called {
		t.Error("model resolver changed despite persistence failure")
	}
	if pending != nil {
		t.Errorf("pending handoff = %+v after persistence failure", pending)
	}
}

func TestFinishPrewalkCanRetryAfterPersistenceFailure(t *testing.T) {
	coordinator := prewalk.New(&prewalk.Arm{Target: piagent.ModelRef{ID: "cheap"}}, false)
	run := &sessionRun{prewalk: coordinator}
	results := []piagent.AgentMessage{piagent.ToolResultMessage{ToolName: "edit"}}
	wantErr := errors.New("database unavailable")
	if err := run.finishPrewalk(results, func(prewalk.Arm) error { return wantErr }, func(prewalk.Arm) {
		t.Fatal("failed persistence applied handoff")
	}); !errors.Is(err, wantErr) {
		t.Fatalf("error = %v, want %v", err, wantErr)
	}
	var applied bool
	if err := run.finishPrewalk(results, func(prewalk.Arm) error { return nil }, func(arm prewalk.Arm) {
		applied = arm.Target.ID == "cheap"
	}); err != nil {
		t.Fatalf("retry handoff: %v", err)
	}
	if !applied || coordinator.Ready() {
		t.Fatalf("retry applied=%v, still-ready=%v", applied, coordinator.Ready())
	}
}

// The wiring between the coordinator and the loop. Each of these three had a
// way to be silently wrong that a coordinator-only test cannot see.

func TestInjectPrewalkSteeringCarriesTheNudgeThenTheChecklist(t *testing.T) {
	coordinator := prewalk.New(&prewalk.Arm{Target: piagent.ModelRef{ID: "cheap"}}, false)

	withNudge := injectPrewalkSteering(nil, coordinator)
	if len(withNudge) != 1 {
		t.Fatalf("steering = %d messages, want the plan nudge", len(withNudge))
	}
	if _, ok := withNudge[0].(piagent.SystemMessage); !ok {
		t.Errorf("the nudge is %T, want a system message so the model reads it as background", withNudge[0])
	}

	coordinator.Observe([]piagent.AgentMessage{piagent.ToolResultMessage{ToolName: "edit"}})
	coordinator.Fire()
	coordinator.Complete()

	withChecklist := injectPrewalkSteering(nil, coordinator)
	if len(withChecklist) != 1 {
		t.Fatalf("steering = %d messages, want the checklist", len(withChecklist))
	}
	if withChecklist[0].(piagent.SystemMessage).Content == withNudge[0].(piagent.SystemMessage).Content {
		t.Error("the checklist is the plan nudge again")
	}
}

func TestInjectPrewalkSteeringIsANoOpWithoutAHandoff(t *testing.T) {
	messages := []piagent.AgentMessage{piagent.UserMessage{Content: piagent.UserText("hi")}}

	got := injectPrewalkSteering(messages, nil)

	if len(got) != 1 {
		t.Fatalf("steering added %d messages with no hand-off", len(got)-1)
	}
}

// The update is taken once. A hand-off applied twice would move a session that
// had already moved.
func TestTakePrewalkUpdateAppliesOnce(t *testing.T) {
	arm := &prewalk.Arm{Target: piagent.ModelRef{ID: "cheap", Provider: "prv_1"}, Thinking: "high"}
	pending := arm

	first := takePrewalkUpdate(&pending)
	if first == nil || first.Model == nil || first.Model.ID != "cheap" {
		t.Fatalf("update = %+v, want the target model", first)
	}
	if first.ThinkingLevel == nil || *first.ThinkingLevel != "high" {
		t.Errorf("thinking = %v, want high", first.ThinkingLevel)
	}

	if second := takePrewalkUpdate(&pending); second != nil {
		t.Errorf("the update was taken twice: %+v", second)
	}
}

// An empty thinking level must leave the session's own alone rather than
// spelling it "off", which is not a level a provider accepts.
func TestTakePrewalkUpdateLeavesThinkingAloneWhenEmpty(t *testing.T) {
	arm := &prewalk.Arm{Target: piagent.ModelRef{ID: "cheap"}}
	pending := arm

	update := takePrewalkUpdate(&pending)

	if update == nil {
		t.Fatal("no update")
	}
	if update.ThinkingLevel != nil {
		t.Errorf("thinking = %q, want it untouched", *update.ThinkingLevel)
	}
}

// Both hooks steer the next turn. If the merge let one win, a hand-off would
// drop the fold's shortened context, or a fold would drop the hand-off's model.
func TestMergeTurnUpdatesKeepsBoth(t *testing.T) {
	context := &piagent.AgentContext{}
	target := piagent.ModelRef{ID: "cheap"}
	handoff := &piagent.AgentLoopTurnUpdate{Model: &target}
	folded := &piagent.AgentLoopTurnUpdate{
		Context:  context,
		Messages: []piagent.AgentMessage{piagent.UserMessage{Content: piagent.UserText("summary")}},
	}

	merged := mergeTurnUpdates(handoff, folded)

	if merged.Model == nil || merged.Model.ID != "cheap" {
		t.Error("the merge dropped the hand-off's model")
	}
	if merged.Context != context {
		t.Error("the merge dropped the fold's context")
	}
	if len(merged.Messages) != 1 {
		t.Error("the merge dropped the fold's messages")
	}
}

func TestMergeTurnUpdatesHandlesOneSidedInputs(t *testing.T) {
	target := piagent.ModelRef{ID: "cheap"}
	handoff := &piagent.AgentLoopTurnUpdate{Model: &target}

	if got := mergeTurnUpdates(handoff, nil); got != handoff {
		t.Error("a lone hand-off was not returned as is")
	}
	if got := mergeTurnUpdates(nil, handoff); got != handoff {
		t.Error("a lone fold was not returned as is")
	}
	if got := mergeTurnUpdates(nil, nil); got != nil {
		t.Error("two nils produced an update")
	}
}
