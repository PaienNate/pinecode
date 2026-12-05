package contractimpl

import (
	"testing"

	"auth/api/contract"
)

func inboxPrompt(id string, delivery contract.SessionInboxDelivery) inboxItem {
	return inboxItem{ID: id, Type: "user", Delivery: delivery}
}

func inboxControl(id, kind string, delivery contract.SessionInboxDelivery) inboxItem {
	return inboxItem{ID: id, Type: kind, Delivery: delivery}
}

// A steer means "before the next model call", so every steer ahead of a move is
// delivered at once, in admission order: a move only changes where the following
// work runs, so it does not hold earlier steers back.
func TestPlanDeliversEverySteerBeforeAMove(t *testing.T) {
	boundary := plan([]inboxItem{
		inboxPrompt("a", contract.SessionInboxDeliverySteer),
		inboxPrompt("b", contract.SessionInboxDeliverySteer),
		inboxControl("c", "move", contract.SessionInboxDeliverySteer),
	}, "steer")

	if boundary.Control != nil {
		t.Fatalf("control = %v, want none", boundary.Control.ID)
	}
	if len(boundary.Prompts) != 2 || boundary.Prompts[0].ID != "a" || boundary.Prompts[1].ID != "b" {
		t.Fatalf("prompts = %v, want [a b]", ids(boundary.Prompts))
	}
}

// A compaction behind steers still goes first: it has to cover what came before
// them, or the steers' text ends up inside the very summary that was meant to
// precede it.
func TestPlanRunsCompactionBehindSteersFirst(t *testing.T) {
	boundary := plan([]inboxItem{
		inboxPrompt("a", contract.SessionInboxDeliverySteer),
		inboxPrompt("b", contract.SessionInboxDeliverySteer),
		inboxControl("cmp", "compaction", contract.SessionInboxDeliverySteer),
	}, "steer")

	if boundary.Control == nil || boundary.Control.ID != "cmp" {
		t.Fatalf("control = %v, want cmp", boundary.Control)
	}
	if len(boundary.Prompts) != 0 {
		t.Fatalf("prompts = %v, want none", ids(boundary.Prompts))
	}
}

// A move changes the Location the turn runs in, so a compaction behind it must
// never be dragged across it: the summary would describe the wrong directory.
func TestPlanHandlesSteeredMoveBeforeCompaction(t *testing.T) {
	boundary := plan([]inboxItem{
		inboxControl("mv", "move", contract.SessionInboxDeliverySteer),
		inboxControl("cmp", "compaction", contract.SessionInboxDeliverySteer),
	}, "steer")

	if boundary.Control == nil || boundary.Control.ID != "mv" {
		t.Fatalf("control = %v, want mv", boundary.Control)
	}
}

// A compaction ahead of the steers goes first, so their text stays verbatim
// after the checkpoint instead of inside the summary meant to precede them.
func TestPlanRunsCompactionBeforeEarlierSteers(t *testing.T) {
	boundary := plan([]inboxItem{
		inboxControl("cmp", "compaction", contract.SessionInboxDeliverySteer),
		inboxPrompt("a", contract.SessionInboxDeliverySteer),
	}, "steer")

	if boundary.Control == nil || boundary.Control.ID != "cmp" {
		t.Fatalf("control = %v, want cmp", boundary.Control)
	}
	if len(boundary.Prompts) != 0 {
		t.Fatalf("prompts = %v, want none", ids(boundary.Prompts))
	}
}

// A queued prompt waits for an input boundary and is taken one at a time, so
// queued work cannot overtake the turn it waits behind.
func TestPlanParksQueuedPromptsAwayFromAnInputBoundary(t *testing.T) {
	pending := []inboxItem{inboxPrompt("q1", contract.SessionInboxDeliveryQueue), inboxPrompt("q2", contract.SessionInboxDeliveryQueue)}

	parked := plan(pending, "steer")
	if !parked.Parked || len(parked.Prompts) != 0 {
		t.Fatalf("at a steer boundary: %+v, want parked", parked)
	}

	taken := plan(pending, "input")
	if len(taken.Prompts) != 1 || taken.Prompts[0].ID != "q1" {
		t.Fatalf("at an input boundary: %v, want [q1]", ids(taken.Prompts))
	}
}

// A queued control is the runner's own work, so it is handed over at a turn
// boundary and never at a steer boundary.
func TestPlanTakesQueuedControlOnlyAtATurnBoundary(t *testing.T) {
	pending := []inboxItem{inboxControl("mv", "move", contract.SessionInboxDeliveryQueue)}

	if parked := plan(pending, "steer"); !parked.Parked {
		t.Fatalf("at a steer boundary: %+v, want parked", parked)
	}
	if taken := plan(pending, "input"); taken.Control == nil || taken.Control.ID != "mv" {
		t.Fatalf("at an input boundary: %+v, want mv", taken)
	}
}

// Nothing pending is its own outcome: the turn stops instead of waiting.
func TestPlanReportsAnEmptyInbox(t *testing.T) {
	if boundary := plan(nil, "input"); !boundary.Empty {
		t.Fatalf("boundary = %+v, want empty", boundary)
	}
}

func ids(items []inboxItem) []string {
	out := make([]string, 0, len(items))
	for _, item := range items {
		out = append(out, item.ID)
	}
	return out
}
