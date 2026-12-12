package piagent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"
)

// llmAll is the simplest possible ConvertToLlm: everything the provider can
// take, nothing else. A real application drops notices here instead.
func llmAll(messages []AgentMessage) ([]Message, error) {
	out := make([]Message, 0, len(messages))
	for _, message := range messages {
		if providerMessage, ok := message.(Message); ok {
			out = append(out, providerMessage)
		}
	}
	return out, nil
}

// scriptedStream answers each model call with the next prepared response, so a
// test controls exactly what the loop sees.
type scriptedStream struct {
	responses []AssistantMessage
	calls     int
}

func (s *scriptedStream) stream(_ context.Context, _ ModelRef, _ []Message, _ StreamOptions) (AssistantEventStream, error) {
	if s.calls >= len(s.responses) {
		return nil, fmt.Errorf("model call %d was not expected", s.calls+1)
	}
	response := s.responses[s.calls]
	s.calls++
	return NewSingleResponseStream(response), nil
}

// fakeTool records what the loop did to it.
type fakeTool struct {
	name     string
	executes int
	args     json.RawMessage
	result   AgentToolResult
}

func (t *fakeTool) Name() string                                         { return t.name }
func (t *fakeTool) Description() string                                  { return "a test tool" }
func (t *fakeTool) Parameters() json.RawMessage                          { return json.RawMessage(`{"type":"object"}`) }
func (t *fakeTool) ExecutionMode() ToolExecutionMode                     { return ToolExecutionParallel }
func (t *fakeTool) PrepareArguments(raw json.RawMessage) json.RawMessage { return raw }

func (t *fakeTool) Execute(_ context.Context, _ ToolCall, args json.RawMessage, _ ToolUpdateFunc) (AgentToolResult, error) {
	t.executes++
	t.args = args
	return t.result, nil
}

// firstToolResult finds the tool result in a run's messages, so a test does not
// depend on how many declaration messages the loop inserted.
func firstToolResult(t *testing.T, messages []AgentMessage) ToolResultMessage {
	t.Helper()
	for _, message := range messages {
		if result, ok := message.(ToolResultMessage); ok {
			return result
		}
	}
	t.Fatalf("no tool result among %d messages", len(messages))
	return ToolResultMessage{}
}

func textMessage(text string) AssistantMessage {
	return AssistantMessage{
		Content:    ContentList{TextContent{Text: text}},
		StopReason: StopStop,
		Timestamp:  1,
	}
}

func toolCallMessage(name string, args string) AssistantMessage {
	return AssistantMessage{
		Content: ContentList{
			ToolCall{ID: "call-1", Name: name, Arguments: json.RawMessage(args)},
		},
		StopReason: StopToolUse,
		Timestamp:  1,
	}
}

// eventTypes lists the event types a sink recorded, for sequence assertions.
func collect(t *testing.T, ctx context.Context, prompts []AgentMessage, agentContext AgentContext, config AgentLoopConfig, streamFn StreamFn) ([]string, []AgentMessage) {
	t.Helper()

	var types []string
	emit := func(event AgentEvent) error {
		types = append(types, string(event.Type))
		return nil
	}

	messages, err := RunAgentLoop(ctx, prompts, agentContext, config, emit, streamFn)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	return types, messages
}

func baseConfig(streamFn StreamFn) AgentLoopConfig {
	return AgentLoopConfig{
		Model:        ModelRef{ID: "test", Provider: "test", API: "test"},
		ConvertToLlm: llmAll,
	}
}

// One prompt, one answer: the exact event sequence a sent message produces.
func TestRunAgentLoopEmitsThePromptThenTheAnswer(t *testing.T) {
	stream := &scriptedStream{responses: []AssistantMessage{textMessage("hello back")}}
	prompt := UserMessage{Content: UserText("hello"), Timestamp: 1}

	types, messages := collect(t, context.Background(), []AgentMessage{prompt}, AgentContext{}, baseConfig(stream.stream), stream.stream)

	want := []string{
		"agent_start", "turn_start",
		"message_start", "message_end",
		"message_start", "message_end",
		"turn_end", "agent_end",
	}
	if strings.Join(types, ",") != strings.Join(want, ",") {
		t.Fatalf("events = %v, want %v", types, want)
	}
	if len(messages) != 2 {
		t.Fatalf("messages = %d, want the prompt and the answer", len(messages))
	}
	answer, ok := messages[1].(AssistantMessage)
	if !ok {
		t.Fatalf("second message = %T, want an AssistantMessage", messages[1])
	}
	if text, ok := answer.Content[0].(TextContent); !ok || text.Text != "hello back" {
		t.Fatalf("answer = %#v", answer.Content)
	}
}

// A tool call runs, its result joins the log, and the loop asks the model again.
func TestRunAgentLoopExecutesAToolCallAndAsksAgain(t *testing.T) {
	tool := &fakeTool{
		name:   "bash",
		result: AgentToolResult{Content: ContentList{TextContent{Text: "file.txt"}}},
	}
	stream := &scriptedStream{responses: []AssistantMessage{
		toolCallMessage("bash", `{"command":"ls"}`),
		textMessage("there is one file"),
	}}
	agentContext := AgentContext{Tools: []AgentTool{tool}}

	types, messages := collect(t, context.Background(), []AgentMessage{UserMessage{Content: UserText("ls"), Timestamp: 1}}, agentContext, baseConfig(stream.stream), stream.stream)

	if tool.executes != 1 {
		t.Fatalf("tool ran %d times, want once", tool.executes)
	}
	if string(tool.args) != `{"command":"ls"}` {
		t.Fatalf("tool args = %s, want the model's arguments", tool.args)
	}
	if stream.calls != 2 {
		t.Fatalf("model calls = %d, want 2", stream.calls)
	}
	if len(messages) != 5 {
		t.Fatalf("messages = %d, want declaration, prompt, call, result, answer", len(messages))
	}

	result := firstToolResult(t, messages)
	if result.IsError {
		t.Fatalf("tool result was an error: %#v", result.Content)
	}
	if text, ok := result.Content[0].(TextContent); !ok || text.Text != "file.txt" {
		t.Fatalf("tool output = %#v", result.Content)
	}
	if !contains(types, "tool_execution_start") || !contains(types, "tool_execution_end") {
		t.Fatalf("events = %v, want the tool execution edges", types)
	}
}

// A response cut off by the token limit must not run its tools: their arguments
// may parse and still be incomplete.
func TestRunAgentLoopFailsToolCallsFromATruncatedMessage(t *testing.T) {
	tool := &fakeTool{name: "bash", result: AgentToolResult{Content: ContentList{TextContent{Text: "ok"}}}}
	truncated := toolCallMessage("bash", `{"command":"rm -rf /tmp/x"}`)
	truncated.StopReason = StopLength
	stream := &scriptedStream{responses: []AssistantMessage{truncated, textMessage("sorry")}}

	_, messages := collect(t, context.Background(), []AgentMessage{UserMessage{Content: UserText("do it"), Timestamp: 1}}, AgentContext{Tools: []AgentTool{tool}}, baseConfig(stream.stream), stream.stream)

	if tool.executes != 0 {
		t.Fatalf("tool ran %d times, want none from a truncated message", tool.executes)
	}
	result := firstToolResult(t, messages)
	if !result.IsError {
		t.Fatal("isError = false, want the call reported as failed")
	}
	if text, ok := result.Content[0].(TextContent); !ok || !strings.Contains(text.Text, "output token limit") {
		t.Fatalf("message = %#v, want the truncation reason", result.Content)
	}
}

// An aborted run still records a result for every call, so no tool call is left
// without an answer in the log.
func TestRunAgentLoopReportsAbortedToolCalls(t *testing.T) {
	tool := &fakeTool{name: "bash", result: AgentToolResult{Content: ContentList{TextContent{Text: "ok"}}}}
	stream := &scriptedStream{responses: []AssistantMessage{
		toolCallMessage("bash", `{"command":"ls"}`),
		textMessage("stopped"),
	}}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, messages := collect(t, ctx, []AgentMessage{UserMessage{Content: UserText("ls"), Timestamp: 1}}, AgentContext{Tools: []AgentTool{tool}}, baseConfig(stream.stream), stream.stream)

	if tool.executes != 0 {
		t.Fatalf("tool ran %d times, want none after an abort", tool.executes)
	}
	result := firstToolResult(t, messages)
	if !result.IsError {
		t.Fatal("isError = false, want an aborted result")
	}
	if text, ok := result.Content[0].(TextContent); !ok || text.Text != "Operation aborted" {
		t.Fatalf("message = %#v, want the abort reason", result.Content)
	}
}

// finishTurn can end the run after a turn, which is how a caller stops the loop
// without killing the process.
func TestRunAgentLoopStopsWhenFinishTurnEnds(t *testing.T) {
	tool := &fakeTool{name: "bash", result: AgentToolResult{Content: ContentList{TextContent{Text: "ok"}}}}
	stream := &scriptedStream{responses: []AssistantMessage{toolCallMessage("bash", `{"command":"ls"}`)}}

	config := baseConfig(stream.stream)
	config.FinishTurn = func(context.Context, AgentTurnContext) (*AgentTurnDecision, error) {
		return &AgentTurnDecision{End: true}, nil
	}

	types, _ := collect(t, context.Background(), []AgentMessage{UserMessage{Content: UserText("ls"), Timestamp: 1}}, AgentContext{Tools: []AgentTool{tool}}, config, stream.stream)

	if stream.calls != 1 {
		t.Fatalf("model calls = %d, want 1: the loop must stop", stream.calls)
	}
	if types[len(types)-1] != "agent_end" {
		t.Fatalf("last event = %q, want agent_end", types[len(types)-1])
	}
}

// A follow-up queued while the agent was finishing restarts it instead of
// letting it stop.
func TestRunAgentLoopContinuesForAFollowUpMessage(t *testing.T) {
	stream := &scriptedStream{responses: []AssistantMessage{textMessage("first"), textMessage("second")}}

	delivered := false
	config := baseConfig(stream.stream)
	config.GetFollowUpMessages = func() ([]AgentMessage, error) {
		if delivered {
			return nil, nil
		}
		delivered = true
		return []AgentMessage{UserMessage{Content: UserText("and more"), Timestamp: 2}}, nil
	}

	_, messages := collect(t, context.Background(), []AgentMessage{UserMessage{Content: UserText("go"), Timestamp: 1}}, AgentContext{}, config, stream.stream)

	if stream.calls != 2 {
		t.Fatalf("model calls = %d, want 2: the follow-up restarts the loop", stream.calls)
	}
	if len(messages) != 4 {
		t.Fatalf("messages = %d, want prompt, answer, follow-up, answer", len(messages))
	}
}

// A tool the model asks for that does not exist becomes an error result, not a
// crash.
func TestRunAgentLoopReportsAnUnknownTool(t *testing.T) {
	stream := &scriptedStream{responses: []AssistantMessage{
		toolCallMessage("missing", `{}`),
		textMessage("adapting"),
	}}

	_, messages := collect(t, context.Background(), []AgentMessage{UserMessage{Content: UserText("go"), Timestamp: 1}}, AgentContext{}, baseConfig(stream.stream), stream.stream)

	result := firstToolResult(t, messages)
	if text, ok := result.Content[0].(TextContent); !ok || !strings.Contains(text.Text, "not found") {
		t.Fatalf("message = %#v, want the missing tool reported", result.Content)
	}
}

// The loop states the tool loadout change to the model before it calls out, so a
// replayed transcript always yields exactly the executable set.
func TestRunAgentLoopDeclaresToolChanges(t *testing.T) {
	tool := &fakeTool{name: "bash", result: AgentToolResult{Content: ContentList{TextContent{Text: "ok"}}}}
	stream := &scriptedStream{responses: []AssistantMessage{textMessage("done")}}

	var declared []string
	emit := func(event AgentEvent) error {
		if system, ok := event.Message.(SystemMessage); ok && event.Type == EventMessageStart {
			declared = append(declared, system.ToolsAdded...)
		}
		return nil
	}

	_, err := RunAgentLoop(context.Background(), []AgentMessage{UserMessage{Content: UserText("go"), Timestamp: 1}}, AgentContext{Tools: []AgentTool{tool}}, baseConfig(stream.stream), emit, stream.stream)
	if err != nil {
		t.Fatalf("run: %v", err)
	}

	if len(declared) != 1 || declared[0] != "bash" {
		t.Fatalf("declared tools = %v, want bash announced once", declared)
	}
}

// Compile-time proof that the stream helpers satisfy their interfaces.
var _ AssistantEventStream = (*singleResponseStream)(nil)
var _ AgentTool = (*fakeTool)(nil)
var _ = io.EOF

func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
