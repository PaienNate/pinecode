package piagent

import "testing"

// A tool that once disappeared must not be announced as removed again: the
// declaration is persisted and replayed, so re-announcing it on every step of
// every turn grows the transcript without bound.
func TestToolStateChangesForgetsARemovedTool(t *testing.T) {
	messages := []AgentMessage{
		SystemMessage{Content: "", ToolsAdded: []string{"read", "shell", "mcp_gone"}},
		SystemMessage{Content: "", ToolsRemoved: []string{"mcp_gone"}},
	}
	tools := []AgentTool{
		&fakeTool{name: "read"},
		&fakeTool{name: "shell"},
	}

	changes := toolStateChangesBetween(messages, tools)

	if len(changes.added) != 0 {
		t.Errorf("added = %v, want none", changes.added)
	}
	if len(changes.removed) != 0 {
		t.Errorf("removed = %v, want none: the removal is already declared", changes.removed)
	}
}

// The same declaration must not be emitted twice in a row.
func TestDeclareToolChangesIsIdempotentAfterARemoval(t *testing.T) {
	context := AgentContext{
		Messages: []AgentMessage{
			SystemMessage{Content: "", ToolsAdded: []string{"read", "mcp_gone"}},
			SystemMessage{Content: "", ToolsRemoved: []string{"mcp_gone"}},
		},
		Tools: []AgentTool{&fakeTool{name: "read"}},
	}
	prompt := []AgentMessage{UserMessage{Content: UserText("hi")}}

	got := declareToolChanges(context, prompt)
	if len(got) != 1 {
		t.Fatalf("declareToolChanges inserted %d messages, want only the prompt: %v", len(got), got)
	}
}

// A genuine change is still announced exactly once.
func TestDeclareToolChangesAnnouncesANewTool(t *testing.T) {
	context := AgentContext{
		Messages: []AgentMessage{SystemMessage{Content: "", ToolsAdded: []string{"read"}}},
		Tools:    []AgentTool{&fakeTool{name: "read"}, &fakeTool{name: "shell"}},
	}
	prompt := []AgentMessage{UserMessage{Content: UserText("hi")}}

	got := declareToolChanges(context, prompt)
	if len(got) != 2 {
		t.Fatalf("declareToolChanges returned %d messages, want the declaration plus the prompt: %v", len(got), got)
	}
	system, ok := got[0].(SystemMessage)
	if !ok {
		t.Fatalf("first message is %T, want a SystemMessage", got[0])
	}
	if len(system.ToolsAdded) != 1 || system.ToolsAdded[0] != "shell" {
		t.Errorf("ToolsAdded = %v, want [shell]", system.ToolsAdded)
	}
}
