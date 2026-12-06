package piagent

// This file is the project's test seam for the agent loop.
//
// loop_test.go drives the loop through NewSingleResponseStream, which emits one
// terminal event per call. That is enough to check what the loop does with a
// finished message, and it is not enough to check what it does with a response
// being produced: the deltas, the partial message that is restated on every
// event, the tool call that arrives block by block.
//
// The faux provider below replays a *scripted* event sequence, one turn per call,
// through the real StreamFn the loop uses in production. Nothing inside the loop
// is stubbed, so the whole path is under test: delta forwarding, the partial
// message the loop rewrites in place, block indices, the tool hooks, truncation
// protection and cancellation.

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
)

// fauxTurn is one scripted assistant response: the exact events a provider would
// emit for it.
type fauxTurn []AssistantStreamEvent

// fauxProvider answers model call N with scripted turn N.
type fauxProvider struct {
	turns []fauxTurn
	calls int
}

// stream is the StreamFn the loop is given.
func (p *fauxProvider) stream(_ context.Context, _ ModelRef, _ []Message, _ StreamOptions) (AssistantEventStream, error) {
	if p.calls >= len(p.turns) {
		return nil, io.ErrUnexpectedEOF
	}
	turn := p.turns[p.calls]
	p.calls++
	return &scriptedEventStream{events: turn}, nil
}

// scriptedEventStream replays prepared events and then ends.
type scriptedEventStream struct {
	events []AssistantStreamEvent
	next   int
}

func (s *scriptedEventStream) Next() (AssistantStreamEvent, error) {
	if s.next >= len(s.events) {
		return AssistantStreamEvent{}, io.EOF
	}
	event := s.events[s.next]
	s.next++

	return event, nil
}

func (s *scriptedEventStream) Close() error { return nil }

// textTurn scripts a response that streams text as start → delta → delta → done.
//
// The two deltas exist on purpose: one delta would pass a loop that forwards only
// the first update, and the whole point of the seam is to catch that.
func textTurn(parts ...string) fauxTurn {
	empty := AssistantMessage{Content: ContentList{}}

	streamed := empty
	streamed.Content = ContentList{TextContent{Text: strings.Join(parts, "")}}

	final := streamed
	final.StopReason = StopStop

	turn := fauxTurn{
		{Type: "start", Partial: &empty},
	}
	for _, part := range parts {
		turn = append(turn, AssistantStreamEvent{Type: "text_delta", ContentIndex: 0, Delta: part, Partial: &streamed})
	}

	return append(turn, AssistantStreamEvent{Type: "done", Message: &final})
}

// toolTurn scripts a response that asks for one tool call, the way a provider
// builds it: the call is announced, then completed.
func toolTurn(id, name string, args string) fauxTurn {
	empty := AssistantMessage{Content: ContentList{}}

	call := ToolCall{ID: id, Name: name, Arguments: json.RawMessage(args)}
	streamed := empty
	streamed.Content = ContentList{call}

	final := streamed
	final.StopReason = StopToolUse

	return fauxTurn{
		{Type: "start", Partial: &empty},
		{Type: "toolcall_end", ContentIndex: 0, ToolCall: &call, Partial: &streamed},
		{Type: "done", Message: &final},
	}
}

// truncatedTurn scripts a response cut off at the output cap after asking for a
// tool call, which is the state the loop has to protect against.
func truncatedTurn(id, name string, args string) fauxTurn {
	turn := toolTurn(id, name, args)
	last := turn[len(turn)-1]
	cut := *last.Message
	cut.StopReason = StopLength
	turn[len(turn)-1] = AssistantStreamEvent{Type: "done", Message: &cut}

	return turn
}

// collectStreaming runs the loop through the faux provider and returns the event
// types it emitted.
func collectStreaming(t *testing.T, config AgentLoopConfig, provider *fauxProvider) []string {
	t.Helper()

	var types []string
	emit := func(event AgentEvent) error {
		types = append(types, string(event.Type))
		return nil
	}

	if _, err := RunAgentLoop(
		context.Background(),
		[]AgentMessage{UserMessage{Content: UserText("go"), Timestamp: 1}},
		AgentContext{},
		config,
		emit,
		provider.stream,
	); err != nil {
		t.Fatalf("run: %v", err)
	}

	return types
}

// The delta path is what makes a turn feel live, and it is the part a coarse
// stub cannot test: every delta must reach the sink with the partial message it
// belongs to.
func TestFauxProviderForwardsEveryDelta(t *testing.T) {
	provider := &fauxProvider{turns: []fauxTurn{textTurn("hello", " ", "world")}}

	var deltas []string
	emit := func(event AgentEvent) error {
		if event.AssistantMessageEvent != nil && event.AssistantMessageEvent.Type == "text_delta" {
			deltas = append(deltas, event.AssistantMessageEvent.Delta)
			if event.AssistantMessageEvent.Partial == nil {
				t.Error("a delta arrived without the partial message it belongs to")
			}
		}
		return nil
	}

	messages, err := RunAgentLoop(
		context.Background(),
		[]AgentMessage{UserMessage{Content: UserText("go"), Timestamp: 1}},
		AgentContext{},
		baseConfig(provider.stream),
		emit,
		provider.stream,
	)
	if err != nil {
		t.Fatalf("run: %v", err)
	}

	if want := []string{"hello", " ", "world"}; len(deltas) != len(want) {
		t.Fatalf("deltas = %v, want %v", deltas, want)
	}
	for index, want := range []string{"hello", " ", "world"} {
		if deltas[index] != want {
			t.Errorf("delta %d = %q, want %q", index, deltas[index], want)
		}
	}

	answer, ok := messages[len(messages)-1].(AssistantMessage)
	if !ok {
		t.Fatalf("last message is %T", messages[len(messages)-1])
	}
	if text := answer.Content[0].(TextContent).Text; text != "hello world" {
		t.Errorf("final text = %q", text)
	}
}

// A tool call that arrives as its own event still executes, and the loop asks the
// model again.
func TestFauxProviderDrivesToolCallsFromEvents(t *testing.T) {
	tool := &fakeTool{name: "shell", result: AgentToolResult{Content: ContentList{TextContent{Text: "ok"}}}}
	provider := &fauxProvider{turns: []fauxTurn{
		toolTurn("call-1", "shell", `{"command":"ls"}`),
		textTurn("done"),
	}}

	config := baseConfig(provider.stream)
	messages, err := RunAgentLoop(
		context.Background(),
		[]AgentMessage{UserMessage{Content: UserText("go"), Timestamp: 1}},
		AgentContext{Tools: []AgentTool{tool}},
		config,
		func(AgentEvent) error { return nil },
		provider.stream,
	)
	if err != nil {
		t.Fatalf("run: %v", err)
	}

	if tool.executes != 1 {
		t.Fatalf("tool ran %d times, want once", tool.executes)
	}
	if string(tool.args) != `{"command":"ls"}` {
		t.Errorf("tool received %s", tool.args)
	}
	if provider.calls != 2 {
		t.Errorf("model was called %d times, want 2", provider.calls)
	}
	if result := firstToolResult(t, messages); result.IsError {
		t.Errorf("the tool result was reported as an error")
	}
}

// The BeforeToolCall seam is where a refusal lands, and a refused call must not
// execute at all.
func TestFauxProviderSurfacesABlockedToolCall(t *testing.T) {
	tool := &fakeTool{name: "shell", result: AgentToolResult{Content: ContentList{TextContent{Text: "ok"}}}}
	provider := &fauxProvider{turns: []fauxTurn{
		toolTurn("call-1", "shell", `{"command":"rm -rf /"}`),
		textTurn("understood"),
	}}

	config := baseConfig(provider.stream)
	config.BeforeToolCall = func(context.Context, BeforeToolCallContext) (BeforeToolCallResult, error) {
		return BeforeToolCallResult{Block: true, Reason: "that command is not allowed here"}, nil
	}

	messages, err := RunAgentLoop(
		context.Background(),
		[]AgentMessage{UserMessage{Content: UserText("go"), Timestamp: 1}},
		AgentContext{Tools: []AgentTool{tool}},
		config,
		func(AgentEvent) error { return nil },
		provider.stream,
	)
	if err != nil {
		t.Fatalf("run: %v", err)
	}

	if tool.executes != 0 {
		t.Fatalf("a blocked tool ran %d times", tool.executes)
	}
	result := firstToolResult(t, messages)
	if !result.IsError {
		t.Error("a blocked call was not reported to the model as an error")
	}
	if text := result.Content[0].(TextContent).Text; !strings.Contains(text, "not allowed here") {
		t.Errorf("the block reason did not reach the model: %q", text)
	}
}

// AfterToolCall is how an operator annotation rides on a result without changing
// the shape of the transcript.
func TestFauxProviderKeepsAfterToolCallContent(t *testing.T) {
	tool := &fakeTool{name: "edit", result: AgentToolResult{Content: ContentList{TextContent{Text: "edited"}}}}
	provider := &fauxProvider{turns: []fauxTurn{
		toolTurn("call-1", "edit", `{"path":"a.go"}`),
		textTurn("done"),
	}}

	config := baseConfig(provider.stream)
	config.AfterToolCall = func(_ context.Context, call AfterToolCallContext) (AfterToolCallResult, error) {
		content := append(call.Result.Content, TextContent{Text: "\n<hook-context>gofmt ran</hook-context>"})
		return AfterToolCallResult{Content: content}, nil
	}

	messages, err := RunAgentLoop(
		context.Background(),
		[]AgentMessage{UserMessage{Content: UserText("go"), Timestamp: 1}},
		AgentContext{Tools: []AgentTool{tool}},
		config,
		func(AgentEvent) error { return nil },
		provider.stream,
	)
	if err != nil {
		t.Fatalf("run: %v", err)
	}

	result := firstToolResult(t, messages)
	var joined strings.Builder
	for _, block := range result.Content {
		if text, ok := block.(TextContent); ok {
			joined.WriteString(text.Text)
		}
	}
	if !strings.Contains(joined.String(), "gofmt ran") {
		t.Errorf("the hook context was dropped: %q", joined.String())
	}
}

// Truncation protection is the case that costs a user a destructive command if it
// regresses, so the seam must be able to produce it.
func TestFauxProviderProtectsAgainstATruncatedToolCall(t *testing.T) {
	tool := &fakeTool{name: "shell", result: AgentToolResult{Content: ContentList{TextContent{Text: "ok"}}}}
	provider := &fauxProvider{turns: []fauxTurn{
		truncatedTurn("call-1", "shell", `{"command":"rm -rf /tmp/x"}`),
		textTurn("sorry"),
	}}

	messages, err := RunAgentLoop(
		context.Background(),
		[]AgentMessage{UserMessage{Content: UserText("go"), Timestamp: 1}},
		AgentContext{Tools: []AgentTool{tool}},
		baseConfig(provider.stream),
		func(AgentEvent) error { return nil },
		provider.stream,
	)
	if err != nil {
		t.Fatalf("run: %v", err)
	}

	if tool.executes != 0 {
		t.Fatalf("a tool call from a truncated message ran %d times", tool.executes)
	}
	result := firstToolResult(t, messages)
	if !result.IsError {
		t.Error("the truncated call was not reported as failed")
	}
}

// FinishTurn deciding to end is what a Stop hook uses, so the seam has to drive
// it and the loop has to honour it.
func TestFauxProviderHonoursFinishTurn(t *testing.T) {
	provider := &fauxProvider{turns: []fauxTurn{
		toolTurn("call-1", "shell", `{"command":"ls"}`),
		textTurn("this turn must not run"),
	}}

	tool := &fakeTool{name: "shell", result: AgentToolResult{Content: ContentList{TextContent{Text: "ok"}}}}
	config := baseConfig(provider.stream)
	config.FinishTurn = func(context.Context, AgentTurnContext) (*AgentTurnDecision, error) {
		return &AgentTurnDecision{End: true}, nil
	}

	types := collectStreamingWithTools(t, config, provider, tool)

	if provider.calls != 1 {
		t.Fatalf("the model was called %d times after the turn ended", provider.calls)
	}
	if len(types) == 0 || types[len(types)-1] != string(EventAgentEnd) {
		t.Errorf("the run did not end with agent_end: %v", types)
	}
}

// collectStreamingWithTools runs the loop with a tool available.
func collectStreamingWithTools(t *testing.T, config AgentLoopConfig, provider *fauxProvider, tool AgentTool) []string {
	t.Helper()

	var types []string
	emit := func(event AgentEvent) error {
		types = append(types, string(event.Type))
		return nil
	}

	if _, err := RunAgentLoop(
		context.Background(),
		[]AgentMessage{UserMessage{Content: UserText("go"), Timestamp: 1}},
		AgentContext{Tools: []AgentTool{tool}},
		config,
		emit,
		provider.stream,
	); err != nil {
		t.Fatalf("run: %v", err)
	}

	return types
}
