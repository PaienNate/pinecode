package agent

import (
	"encoding/json"
	"testing"
)

func TestLoopGuardWarnsAtThreeAndStopsAtFive(t *testing.T) {
	g := NewLoopGuard()
	args := json.RawMessage(`{"command":"go test ./..."}`)
	out := "FAIL: syntax error"

	for i := 1; i <= 5; i++ {
		g.StartTurn()
		reps, warn, stop := g.ObserveCall("shell", args, out)
		if reps != i {
			t.Fatalf("iter %d: repeats = %d, want %d", i, reps, i)
		}
		if warn != (i >= LoopWarnAfter) {
			t.Fatalf("iter %d: warn = %v, want %v", i, warn, i >= LoopWarnAfter)
		}
		if stop != (i >= LoopStopAfter) {
			t.Fatalf("iter %d: stop = %v, want %v", i, stop, i >= LoopStopAfter)
		}
		g.EndTurn()
	}

	if stopped, reason := g.Stopped(); !stopped || reason == "" {
		t.Fatalf("expected stopped=true with reason, got %v %q", stopped, reason)
	}
}

func TestLoopGuardResetsWhenOutputChanges(t *testing.T) {
	g := NewLoopGuard()
	args := json.RawMessage(`{"command":"go test"}`)

	for i := 0; i < 4; i++ {
		g.StartTurn()
		g.ObserveCall("shell", args, "error A")
		g.EndTurn()
	}
	// Output changed after an edit -> counter must reset.
	g.StartTurn()
	reps, warn, stop := g.ObserveCall("shell", args, "PASS")
	g.EndTurn()
	if reps != 1 || warn || stop {
		t.Fatalf("changed output should reset: reps=%d warn=%v stop=%v", reps, warn, stop)
	}
}

func TestLoopGuardCatchesMultiToolCycle(t *testing.T) {
	g := NewLoopGuard()
	for i := 1; i <= LoopStopAfter; i++ {
		g.StartTurn()
		g.ObserveCall("read", json.RawMessage(`{"path":"a.go"}`), "pkg main")
		g.ObserveCall("shell", json.RawMessage(`{"command":"go build"}`), "build failed")
		reps, warn, stop := g.EndTurn()
		if reps != i || warn != (i >= LoopWarnAfter) || stop != (i >= LoopStopAfter) {
			t.Fatalf("cycle %d: reps=%d warn=%v stop=%v", i, reps, warn, stop)
		}
	}
	if stopped, _ := g.Stopped(); !stopped {
		t.Fatal("expected multi-tool cycle to trip loop guard")
	}
}

func TestCostBudgetEnforcement(t *testing.T) {
	unlimited := NewCostBudget(0, 100)
	if exceeded, _, _ := unlimited.Exceeded(); exceeded {
		t.Fatal("limit=0 must never exceed")
	}

	b := NewCostBudget(2.0, 1.5)
	if exceeded, _, _ := b.Exceeded(); exceeded {
		t.Fatal("1.5 < 2.0 must not exceed")
	}
	b.Add(0.55)
	if exceeded, spent, limit := b.Exceeded(); !exceeded || spent < 2.0 || limit != 2.0 {
		t.Fatalf("expected exceeded: %v spent=%f limit=%f", exceeded, spent, limit)
	}
	if b.BlockReason() == "" {
		t.Fatal("expected non-empty block reason")
	}
}
