package contractimpl

import (
	"slices"
	"testing"

	piagent "github.com/PaienNate/pineagent"

	"auth/api/contract"
)

func TestStepStartsWithFreshClock(t *testing.T) {
	s := streamTurn{}
	s.start()
	s.markOutput()
	s.streamed = 1
	s.start()
	if s.firstTokenSet || s.firstToken != 0 || s.streamed != 0 {
		t.Fatal("next step inherited previous response's clock")
	}
}

func TestToolCallAlwaysCreatesOneLiveCard(t *testing.T) {
	for _, prefix := range []string{"end-only", "start-and-end"} {
		t.Run(prefix, func(t *testing.T) {
			events, stop := contract.SubscribeEvents()
			defer stop()
			s := streamTurn{}
			s.start()
			call := &piagent.ToolCall{ID: "call_read", Name: "read"}
			if prefix == "start-and-end" {
				s.stream(piagent.AssistantStreamEvent{Type: "toolcall_start", ToolCall: call})
			}
			s.stream(piagent.AssistantStreamEvent{Type: "toolcall_end", ToolCall: call})
			var types []string
			for len(events) > 0 {
				types = append(types, (<-events)["type"].(string))
			}
			want := []string{"session.step.started", "session.step.first-token", "session.tool.input.started", "session.tool.input.ended", "session.tool.called"}
			if !slices.Equal(types, want) {
				t.Fatalf("events=%v want=%v", types, want)
			}
		})
	}
}
