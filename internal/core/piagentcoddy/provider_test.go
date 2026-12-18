package piagentcoddy

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	piagent "github.com/PaienNate/pineagent"

	"auth/internal/llm"
)

// testModel is the model every streamed answer is attributed to.
var testModel = piagent.ModelRef{ID: "deepseek-flash", Provider: "prv_test", API: "deepseek"}

// fakeProvider replays prepared chunks, which is how a test controls exactly
// what coddy's layer reports.
type fakeProvider struct {
	chunks   []llm.StreamChunk
	response *llm.Response
	err      error
	// block makes Stream wait for cancellation, for the abort test.
	block bool
	mu    sync.Mutex
	got   [][]llm.Message
	tools []([]llm.ToolDefinition)
}

func (p *fakeProvider) Complete(context.Context, []llm.Message, []llm.ToolDefinition) (*llm.Response, error) {
	return p.response, p.err
}

func (p *fakeProvider) Stream(ctx context.Context, messages []llm.Message, tools []llm.ToolDefinition, onChunk func(llm.StreamChunk)) (*llm.Response, error) {
	p.mu.Lock()
	p.got = append(p.got, messages)
	p.tools = append(p.tools, tools)
	p.mu.Unlock()

	if p.block {
		<-ctx.Done()
		return nil, ctx.Err()
	}

	for _, chunk := range p.chunks {
		onChunk(chunk)
	}
	return p.response, p.err
}

// Every message kind pi can send has to reach coddy in its own shape, or the
// request is wrong before a provider ever sees it.
func TestToLLMMessagesMapsEveryRole(t *testing.T) {
	messages := []piagent.Message{
		piagent.SystemMessage{Content: "you are helpful"},
		piagent.UserMessage{Content: piagent.UserText("hello")},
		piagent.UserMessage{Content: piagent.UserBlocks{
			piagent.TextContent{Text: "look at this"},
			piagent.ImageContent{Data: "aGk=", MIMEType: "image/png"},
		}},
		piagent.AssistantMessage{Content: piagent.ContentList{
			piagent.ThinkingContent{Thinking: "hmm", ThinkingSignature: "sig"},
			piagent.TextContent{Text: "listing"},
			piagent.ToolCall{ID: "c1", Name: "bash", Arguments: json.RawMessage(`{"command":"ls"}`)},
		}},
		piagent.ToolResultMessage{
			ToolCallID: "c1",
			ToolName:   "bash",
			Content:    piagent.ContentList{piagent.TextContent{Text: "file.txt"}},
		},
	}

	converted, err := ToLLMMessages(messages)
	if err != nil {
		t.Fatalf("convert: %v", err)
	}
	if len(converted) != 5 {
		t.Fatalf("messages = %d, want 5", len(converted))
	}

	if converted[0].Role != llm.RoleSystem || converted[0].Content != "you are helpful" {
		t.Fatalf("system = %+v", converted[0])
	}

	// A tool declaration in pi's transcript carries no text of its own: it exists so the runtime
	// knows which tools a turn may call. Sent as an empty system message it makes an OpenAI-shaped
	// provider answer 400 "system message must have content", so it must not reach the wire.
	declared, err := ToLLMMessages([]piagent.Message{
		piagent.SystemMessage{Content: "you are helpful"},
		piagent.SystemMessage{Content: "", ToolsAdded: []string{"bash"}},
		piagent.UserMessage{Content: piagent.UserText("hello")},
	})
	if err != nil {
		t.Fatalf("convert with a tool declaration: %v", err)
	}
	for _, message := range declared {
		if message.Role == llm.RoleSystem && strings.TrimSpace(message.Content) == "" {
			t.Fatalf("an empty system message reached the provider: %+v", message)
		}
	}
	if len(declared) != 2 {
		t.Fatalf("messages with a tool declaration = %d, want 2", len(declared))
	}
	if converted[1].Role != llm.RoleUser || converted[1].Content != "hello" {
		t.Fatalf("user = %+v", converted[1])
	}

	// A multimodal body keeps its images apart from the text.
	if converted[2].Content != "look at this" {
		t.Fatalf("multimodal text = %q", converted[2].Content)
	}
	if len(converted[2].ImageParts) != 1 || converted[2].ImageParts[0].DataURL != "data:image/png;base64,aGk=" {
		t.Fatalf("images = %+v, want one data URL", converted[2].ImageParts)
	}

	// Reasoning and its signature have to survive verbatim: Anthropic rejects a
	// replayed thinking block without it.
	if converted[3].Reasoning != "hmm" || converted[3].ReasoningSignature != "sig" {
		t.Fatalf("reasoning = %q sig = %q", converted[3].Reasoning, converted[3].ReasoningSignature)
	}
	if converted[3].Content != "listing" {
		t.Fatalf("assistant text = %q", converted[3].Content)
	}
	if len(converted[3].ToolCalls) != 1 || converted[3].ToolCalls[0].InputJSON != `{"command":"ls"}` {
		t.Fatalf("tool calls = %+v", converted[3].ToolCalls)
	}

	if converted[4].Role != llm.RoleTool || converted[4].ToolCallID != "c1" || converted[4].Content != "file.txt" {
		t.Fatalf("tool result = %+v", converted[4])
	}
}

// A tool's schema is JSON Schema already, so it has to be handed over as such,
// not stringified.
func TestToLLMToolsPassesTheSchemaThrough(t *testing.T) {
	tool := &stubTool{name: "bash", schema: json.RawMessage(`{"type":"object","required":["command"]}`)}

	tools := ToLLMTools([]piagent.AgentTool{tool})
	if len(tools) != 1 {
		t.Fatalf("tools = %d, want 1", len(tools))
	}
	if tools[0].Name != "bash" || tools[0].Description != "a stub tool" {
		t.Fatalf("tool = %+v", tools[0])
	}
	if schema, ok := tools[0].InputSchema.(json.RawMessage); !ok || string(schema) != `{"type":"object","required":["command"]}` {
		t.Fatalf("schema = %#v, want the raw JSON schema", tools[0].InputSchema)
	}
}

// coddy reports a tool call in three stages and already accumulates its
// arguments, so the adapter must produce pi's three events around them.
func TestStreamEmitsTheToolCallSequence(t *testing.T) {
	provider := &fakeProvider{
		chunks: []llm.StreamChunk{
			{ReasoningDelta: "thinking"},
			{ToolCallNamed: &llm.ToolCall{Name: "clock"}},
			{ToolCallDelta: &llm.ToolCall{InputJSON: `{"zone":"UTC"}`}},
			{ToolCall: &llm.ToolCall{ID: "call-1", Name: "clock", InputJSON: `{"zone":"UTC"}`}},
		},
		response: &llm.Response{
			StopReason:   "tool_use",
			ToolCalls:    []llm.ToolCall{{ID: "call-1", Name: "clock", InputJSON: `{"zone":"UTC"}`}},
			InputTokens:  292,
			OutputTokens: 96,
		},
	}

	events, final := drain(t, newStream(context.Background(), provider, testModel, nil, nil, piagent.StreamOptions{}))
	types := eventTypes(events)

	want := []string{
		"start", "thinking_start", "thinking_delta", "thinking_end",
		"toolcall_start", "toolcall_delta", "toolcall_end", "done",
	}
	if strings.Join(types, ",") != strings.Join(want, ",") {
		t.Fatalf("events = %v, want %v", types, want)
	}

	if len(final.ToolCalls()) != 1 {
		t.Fatalf("final tool calls = %d, want 1", len(final.ToolCalls()))
	}
	call := final.ToolCalls()[0]
	if call.ID != "call-1" || call.Name != "clock" || string(call.Arguments) != `{"zone":"UTC"}` {
		t.Fatalf("final call = %+v", call)
	}
	if final.StopReason != piagent.StopToolUse {
		t.Fatalf("stopReason = %q, want toolUse", final.StopReason)
	}
	if final.Usage.Input != 292 || final.Usage.Output != 96 {
		t.Fatalf("usage = %+v", final.Usage)
	}
	if final.Model != "deepseek-flash" || final.Provider != "prv_test" {
		t.Fatalf("model = %q provider = %q, want the model that answered", final.Model, final.Provider)
	}
}

// Reasoning arrives as deltas with no start event, so the adapter has to open
// and close the thinking block around them.
func TestStreamEmitsThinkingAndTextBlocks(t *testing.T) {
	provider := &fakeProvider{
		chunks: []llm.StreamChunk{
			{ReasoningDelta: "step "},
			{ReasoningDelta: "one"},
			{TextDelta: "三个"},
			{TextDelta: "字"},
		},
		response: &llm.Response{
			Reasoning:       "step one",
			Content:         "三个字",
			StopReason:      "end_turn",
			InputTokens:     33,
			OutputTokens:    152,
			ReasoningTokens: 148,
		},
	}

	events, final := drain(t, newStream(context.Background(), provider, testModel, nil, nil, piagent.StreamOptions{}))
	types := eventTypes(events)

	want := []string{
		"start", "thinking_start", "thinking_delta", "thinking_delta", "thinking_end",
		"text_start", "text_delta", "text_delta", "text_end", "done",
	}
	if strings.Join(types, ",") != strings.Join(want, ",") {
		t.Fatalf("events = %v, want %v", types, want)
	}

	// The end event carries the accumulated block, which is what a UI renders
	// when the deltas were only kept for the animation.
	for _, event := range events {
		if event.Type == "text_end" && event.Content != "三个字" {
			t.Fatalf("text_end content = %q, want the accumulated text", event.Content)
		}
		if event.Type == "thinking_end" && event.Content != "step one" {
			t.Fatalf("thinking_end content = %q, want the accumulated reasoning", event.Content)
		}
	}

	if len(final.Content) != 2 {
		t.Fatalf("final blocks = %d, want thinking and text", len(final.Content))
	}
	if thinking, ok := final.Content[0].(piagent.ThinkingContent); !ok || thinking.Thinking != "step one" {
		t.Fatalf("first block = %#v", final.Content[0])
	}
	if text, ok := final.Content[1].(piagent.TextContent); !ok || text.Text != "三个字" {
		t.Fatalf("second block = %#v", final.Content[1])
	}
	if final.Usage.Reasoning == nil || *final.Usage.Reasoning != 148 {
		t.Fatalf("reasoning usage = %v, want 148", final.Usage.Reasoning)
	}
}

// A provider failure reaches the iterator as an error, which is what makes the
// agent record a failed turn instead of a silent empty answer.
func TestStreamReportsAProviderFailure(t *testing.T) {
	provider := &fakeProvider{err: errors.New("provider is down")}

	s := newStream(context.Background(), provider, testModel, nil, nil, piagent.StreamOptions{})
	defer s.Close()

	var lastErr error
	for range 1000 {
		_, err := s.Next()
		if err != nil {
			lastErr = err
			break
		}
	}
	if lastErr == nil {
		t.Fatal("the iterator never reported the provider's failure")
	}
	if !strings.Contains(lastErr.Error(), "provider is down") {
		t.Fatalf("error = %v, want the provider's failure", lastErr)
	}
	if errors.Is(lastErr, context.Canceled) {
		t.Fatal("a provider failure was reported as a cancellation")
	}
}

// Cancelling the turn must end the iterator instead of leaving the bridge
// goroutine blocked on a send.
func TestStreamEndsWhenTheContextIsCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	provider := &fakeProvider{block: true}

	s := newStream(ctx, provider, testModel, nil, nil, piagent.StreamOptions{})
	defer s.Close()

	cancel()

	finished := make(chan struct{})
	go func() {
		defer close(finished)
		for {
			if _, err := s.Next(); err != nil {
				return
			}
		}
	}()

	select {
	case <-finished:
	case <-time.After(2 * time.Second):
		t.Fatal("the iterator did not end after the context was cancelled")
	}
}

// stubTool is the smallest AgentTool that reports a schema.
type stubTool struct {
	name   string
	schema json.RawMessage
}

func (t *stubTool) Name() string                                         { return t.name }
func (t *stubTool) Description() string                                  { return "a stub tool" }
func (t *stubTool) Parameters() json.RawMessage                          { return t.schema }
func (t *stubTool) ExecutionMode() piagent.ToolExecutionMode             { return piagent.ToolExecutionParallel }
func (t *stubTool) PrepareArguments(raw json.RawMessage) json.RawMessage { return raw }

func (t *stubTool) Execute(context.Context, piagent.ToolCall, json.RawMessage, piagent.ToolUpdateFunc) (piagent.AgentToolResult, error) {
	return piagent.AgentToolResult{}, nil
}

// drain reads a stream to its end, returning the events and the final message.
func drain(t *testing.T, s piagent.AssistantEventStream) ([]piagent.AssistantStreamEvent, piagent.AssistantMessage) {
	t.Helper()
	defer s.Close()

	var events []piagent.AssistantStreamEvent
	for {
		event, err := s.Next()
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			t.Fatalf("next: %v", err)
		}
		events = append(events, event)
		if event.Type == "done" {
			if event.Message == nil {
				t.Fatal("done event carried no message")
			}
			return events, *event.Message
		}
	}
	t.Fatal("the stream ended without a done event")
	return nil, piagent.AssistantMessage{}
}

// eventTypes lists the event types a stream produced.
func eventTypes(events []piagent.AssistantStreamEvent) []string {
	types := make([]string, 0, len(events))
	for _, event := range events {
		types = append(types, event.Type)
	}
	return types
}

func TestStreamForwardsAgentToolEvents(t *testing.T) {
	provider := &fakeProvider{
		chunks: []llm.StreamChunk{
			{AgentTool: &llm.AgentToolCall{ID: "t1", Title: "read README.md", Kind: "read", Status: "in_progress", Input: `{"path":"README.md"}`}},
			{AgentTool: &llm.AgentToolCall{ID: "t1", Title: "read README.md", Kind: "read", Status: "completed", Input: `{"path":"README.md"}`, Output: "# Hello"}},
			{TextDelta: "Done"},
		},
		response: &llm.Response{Content: "Done", StopReason: "end_turn"},
	}
	streamFn := NewStreamFn(func(piagent.ModelRef) (llm.Provider, error) { return provider, nil })
	s, err := streamFn(context.Background(), piagent.ModelRef{ID: "m", Provider: "p"}, nil, piagent.StreamOptions{})
	if err != nil {
		t.Fatalf("streamFn: %v", err)
	}
	events, msg := drain(t, s)
	got := eventTypes(events)
	want := []string{"start", "agent_tool", "agent_tool", "text_start", "text_delta", "text_end", "done"}
	if len(got) != len(want) {
		t.Fatalf("events = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("event[%d] = %q, want %q (all=%v)", i, got[i], want[i], got)
		}
	}
	if events[1].AgentTool == nil || events[1].AgentTool.ID != "t1" || events[1].AgentTool.Status != "in_progress" {
		t.Fatalf("first agent_tool = %+v", events[1].AgentTool)
	}
	if events[2].AgentTool == nil || events[2].AgentTool.Status != "completed" || events[2].AgentTool.Output != "# Hello" {
		t.Fatalf("second agent_tool = %+v", events[2].AgentTool)
	}
	if len(msg.Content) != 1 {
		t.Fatalf("final content blocks = %d, want 1 (agent tools must not become local ToolCalls)", len(msg.Content))
	}
}

func TestStreamParallelToolCallsPreserveContentIndices(t *testing.T) {
	provider := &fakeProvider{
		chunks: []llm.StreamChunk{
			{ToolCallNamed: &llm.ToolCall{ID: "call_1", Name: "read"}},
			{ToolCallNamed: &llm.ToolCall{ID: "call_2", Name: "grep"}},
			{ToolCallDelta: &llm.ToolCall{ID: "call_1", Name: "read", InputJSON: `{"path":"a.go"}`}},
			{ToolCallDelta: &llm.ToolCall{ID: "call_2", Name: "grep", InputJSON: `{"pattern":"foo"}`}},
			{ToolCall: &llm.ToolCall{ID: "call_1", Name: "read", InputJSON: `{"path":"a.go"}`}},
			{ToolCall: &llm.ToolCall{ID: "call_2", Name: "grep", InputJSON: `{"pattern":"foo"}`}},
		},
		response: &llm.Response{
			StopReason: "tool_use",
			ToolCalls: []llm.ToolCall{
				{ID: "call_1", Name: "read", InputJSON: `{"path":"a.go"}`},
				{ID: "call_2", Name: "grep", InputJSON: `{"pattern":"foo"}`},
			},
		},
	}
	s := newStream(context.Background(), provider, testModel, nil, nil, piagent.StreamOptions{})
	events, _ := drain(t, s)

	startIdx := map[string]int{}
	endIdx := map[string]int{}
	deltaIdx := map[string]int{}
	for _, ev := range events {
		switch ev.Type {
		case "toolcall_start":
			if ev.ToolCall == nil || ev.ToolCall.ID == "" {
				t.Fatalf("spurious empty toolcall_start at index %d", ev.ContentIndex)
			}
			startIdx[ev.ToolCall.ID] = ev.ContentIndex
		case "toolcall_delta":
			if ev.ToolCall != nil {
				deltaIdx[ev.ToolCall.ID] = ev.ContentIndex
			}
		case "toolcall_end":
			if ev.ToolCall != nil {
				endIdx[ev.ToolCall.ID] = ev.ContentIndex
			}
		}
	}
	for _, id := range []string{"call_1", "call_2"} {
		if startIdx[id] != deltaIdx[id] || startIdx[id] != endIdx[id] {
			t.Fatalf("%s indices mismatched: start=%d delta=%d end=%d", id, startIdx[id], deltaIdx[id], endIdx[id])
		}
	}
	if startIdx["call_1"] == startIdx["call_2"] {
		t.Fatalf("parallel calls collided on index %d", startIdx["call_1"])
	}
}

func TestToLLMMessagesPropagatesEphemeralDropsOrphanToolAndFlagsInvalidJSON(t *testing.T) {
	msgs := []piagent.Message{
		piagent.ToolResultMessage{ToolCallID: "orphan_id", ToolName: "read", Content: piagent.ContentList{piagent.TextContent{Text: "drop me"}}},
		piagent.UserMessage{Content: piagent.UserText("reminder"), Ephemeral: true},
	}
	got, err := ToLLMMessages(msgs)
	if err != nil {
		t.Fatalf("ToLLMMessages: %v", err)
	}
	if len(got) != 1 || got[0].Role != llm.RoleUser || !got[0].Ephemeral {
		t.Fatalf("got = %+v, want single ephemeral user message with orphan dropped", got)
	}
	if args := string(sanitizeToolCallArgs(`{"path":"unterminated`)); !strings.Contains(args, "__pinecode_invalid_json__") {
		t.Fatalf("sanitizeToolCallArgs(truncated) = %q, want invalid JSON sentinel", args)
	}
	if args := string(sanitizeToolCallArgs("")); args != "{}" {
		t.Fatalf("sanitizeToolCallArgs(empty) = %q, want {}", args)
	}
}
