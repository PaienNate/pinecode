package prewalk

import (
	"testing"

	piagent "github.com/PaienNate/pineagent"
)

func result(tool string, failed bool) piagent.AgentMessage {
	return piagent.ToolResultMessage{ToolCallID: "c1", ToolName: tool, IsError: failed}
}

// The gate is what stops a hand-off from firing mid-investigation. A model that
// has not written a plan yet is still thinking, and moving it then hands the
// cheap model a half-formed task.
func TestGateBlocksUntilAPlanIsRecorded(t *testing.T) {
	c := New(&Arm{Target: piagent.ModelRef{ID: "cheap"}}, true)

	c.Observe([]piagent.AgentMessage{result("edit", false)})
	if c.Ready() {
		t.Fatal("the hand-off fired before any plan was recorded")
	}

	c.Observe([]piagent.AgentMessage{result("todowrite", false)})
	if !c.Ready() {
		t.Fatal("the hand-off did not fire after the gate opened")
	}
}

// A session with no gate tool has nothing to open, so its gate is open from the
// start rather than never.
func TestGateIsOpenWithoutTheGateTool(t *testing.T) {
	c := New(&Arm{Target: piagent.ModelRef{ID: "cheap"}}, false)

	c.Observe([]piagent.AgentMessage{result("write", false)})
	if !c.Ready() {
		t.Fatal("a session with no gate tool never became ready")
	}
}

// A gate call that failed recorded no plan, so it must not open the gate.
func TestFailedGateCallDoesNotOpenTheGate(t *testing.T) {
	c := New(&Arm{Target: piagent.ModelRef{ID: "cheap"}}, true)

	c.Observe([]piagent.AgentMessage{result("todowrite", true)})
	c.Observe([]piagent.AgentMessage{result("edit", false)})

	if c.Ready() {
		t.Fatal("a failed gate call opened the gate")
	}
}

// An edit that failed still means the model moved from thinking to doing, and
// fixing it is exactly the cheap model's job.
func TestFailedActionStillTriggers(t *testing.T) {
	c := New(&Arm{Target: piagent.ModelRef{ID: "cheap"}}, true)

	c.Observe([]piagent.AgentMessage{result("todowrite", false)})
	c.Observe([]piagent.AgentMessage{result("edit", true)})

	if !c.Ready() {
		t.Fatal("a failed edit did not trigger the hand-off")
	}
}

// apply_patch counts as an action too: a session that edits only through
// patches would otherwise never hand off.
func TestApplyPatchCountsAsAnAction(t *testing.T) {
	c := New(&Arm{Target: piagent.ModelRef{ID: "cheap"}}, false)

	c.Observe([]piagent.AgentMessage{result("apply_patch", false)})

	if !c.Ready() {
		t.Fatal("apply_patch did not trigger the hand-off")
	}
}

// Reading tools are not actions: grepping is still investigation.
func TestReadOnlyToolsDoNotTrigger(t *testing.T) {
	c := New(&Arm{Target: piagent.ModelRef{ID: "cheap"}}, false)

	c.Observe([]piagent.AgentMessage{result("read", false), result("grep", false), result("shell", false)})

	if c.Ready() {
		t.Fatal("a read-only turn triggered the hand-off")
	}
}

func TestConfiguredTriggerRequiresSuccessfulProposal(t *testing.T) {
	c := NewWithTrigger(&Arm{Target: piagent.ModelRef{ID: "cheap"}}, false, map[string]bool{"propose": true}, true)
	c.Observe([]piagent.AgentMessage{result("write", false)})
	if c.Ready() {
		t.Fatal("ordinary write triggered the configured hand-off")
	}
	c.Observe([]piagent.AgentMessage{result("propose", true)})
	if c.Ready() {
		t.Fatal("failed proposal triggered the configured hand-off")
	}
	c.Observe([]piagent.AgentMessage{result("propose", false)})
	if !c.Ready() {
		t.Fatal("successful proposal did not trigger the configured hand-off")
	}
}

// One hand-off per session: the second edit must not move the session again.
func TestFireIsOneShot(t *testing.T) {
	c := New(&Arm{Target: piagent.ModelRef{ID: "cheap"}}, false)
	c.Observe([]piagent.AgentMessage{result("edit", false)})

	if _, ok := c.Fire(); !ok {
		t.Fatal("the first fire returned nothing")
	}
	if !c.Ready() {
		t.Fatal("Fire consumed the arm before the caller persisted it")
	}
	c.Complete()
	if c.Ready() {
		t.Fatal("the coordinator stayed ready after firing")
	}
	if _, ok := c.Fire(); ok {
		t.Fatal("a second fire returned a hand-off")
	}
	if !c.Spent() {
		t.Fatal("a fired coordinator does not report itself spent")
	}
}

// A manual model selection owns the session, so prewalk must stand down.
func TestDisarmCancelsTheHandOff(t *testing.T) {
	c := New(&Arm{Target: piagent.ModelRef{ID: "cheap"}}, false)
	c.Observe([]piagent.AgentMessage{result("edit", false)})

	c.Disarm()

	if c.Armed() {
		t.Fatal("a disarmed coordinator still reports itself armed")
	}
	if _, ok := c.Fire(); ok {
		t.Fatal("a disarmed coordinator fired")
	}
}

// The nudge rides in front of every request while the hand-off is pending, and
// stops once it has fired: a target that read "write a plan first" after the
// plan was written would write a second one.
func TestNudgeOnlyWhileArmed(t *testing.T) {
	c := New(&Arm{Target: piagent.ModelRef{ID: "cheap"}}, false)

	if _, ok := c.Nudge(); !ok {
		t.Fatal("an armed coordinator injected no nudge")
	}

	c.Observe([]piagent.AgentMessage{result("edit", false)})
	c.Fire()
	c.Complete()

	if _, ok := c.Nudge(); ok {
		t.Fatal("a fired coordinator still injected the plan nudge")
	}
}

// The checklist exists because the expensive model left: nothing else reviews
// the target, so it must arrive with the hand-off and not before.
func TestChecklistOnlyAfterFiring(t *testing.T) {
	c := New(&Arm{Target: piagent.ModelRef{ID: "cheap"}}, false)

	if _, ok := c.Checklist(); ok {
		t.Fatal("the checklist arrived before the hand-off")
	}

	c.Observe([]piagent.AgentMessage{result("edit", false)})
	c.Fire()
	c.Complete()

	if _, ok := c.Checklist(); !ok {
		t.Fatal("the checklist did not arrive after the hand-off")
	}
}

// Arming a session that cannot make an action call would only steer nudges, so
// the caller asks first.
func TestHasActionTool(t *testing.T) {
	if HasActionTool([]string{"read", "grep"}) {
		t.Error("a read-only face reported an action tool")
	}
	if !HasActionTool([]string{"read", "apply_patch"}) {
		t.Error("a face with apply_patch reported no action tool")
	}
}

func TestHasGateTool(t *testing.T) {
	if HasGateTool([]string{"read", "edit"}) {
		t.Error("a face without todowrite reported a gate")
	}
	if !HasGateTool([]string{"read", "todowrite"}) {
		t.Error("a face with todowrite reported no gate")
	}
}

func TestWouldBeNoop(t *testing.T) {
	a := piagent.ModelRef{Provider: "prv_1", ID: "model-a"}
	b := piagent.ModelRef{Provider: "prv_1", ID: "model-b"}
	if WouldBeNoop(a, "high", b, "high") {
		t.Error("different model reported as noop")
	}
	if !WouldBeNoop(a, "high", a, "") {
		t.Error("same model with empty target thinking should be noop")
	}
	if !WouldBeNoop(a, "high", a, "high") {
		t.Error("same model and same thinking should be noop")
	}
	if WouldBeNoop(a, "high", a, "low") {
		t.Error("same model with different thinking should not be noop")
	}
	if WouldBeNoop(a, "high", a, "off") {
		t.Error("same model dropping thinking from high to off should not be noop")
	}
	if !WouldBeNoop(a, "", a, "off") {
		t.Error("same model with no thinking and target off should be noop")
	}
}

func TestStartupOptionsValidate(t *testing.T) {
	if err := (StartupOptions{Prewalk: true}).Validate(); err != nil {
		t.Fatalf("--prewalk rejected: %v", err)
	}
	if err := (StartupOptions{NoPrewalk: true}).Validate(); err != nil {
		t.Fatalf("--no-prewalk rejected: %v", err)
	}
	if err := (StartupOptions{NoPrewalk: true, Prewalk: true}).Validate(); err == nil {
		t.Fatal("--no-prewalk + --prewalk should be rejected")
	}
	if err := (StartupOptions{NoPrewalk: true, PrewalkInto: "prv/m"}).Validate(); err == nil {
		t.Fatal("--no-prewalk + --prewalk-into should be rejected")
	}
}
