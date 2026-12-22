package planmode

import "testing"

// Plan mode is selected by the Plan agent; Build is the execution agent.
func TestActiveFollowsAgent(t *testing.T) {
	if !Active(AgentID) {
		t.Error("plan mode was inactive on the plan agent")
	}
	if Active(BuildAgentID) {
		t.Error("plan mode was active on the build agent")
	}
	if Active("") {
		t.Error("plan mode was active with no agent")
	}
}

func TestDefaultAgent(t *testing.T) {
	if got := DefaultAgent(true); got != AgentID {
		t.Errorf("DefaultAgent(true) = %q, want %q", got, AgentID)
	}
	if got := DefaultAgent(false); got != BuildAgentID {
		t.Errorf("DefaultAgent(false) = %q, want %q", got, BuildAgentID)
	}
}
