package piagent

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"
)

func userText(text string) AgentMessage {
	return UserMessage{Content: UserText(text), Timestamp: 1}
}

// A queue drains everything at once, or one message at a time so three quick
// corrections each get an answer.
func TestPendingMessageQueueDrainModes(t *testing.T) {
	queue := NewPendingMessageQueue(QueueOneAtATime)
	queue.Enqueue(userText("first"))
	queue.Enqueue(userText("second"))

	if got := queue.Peek(); len(got) != 1 {
		t.Fatalf("peek = %d messages, want 1 in one-at-a-time mode", len(got))
	}
	if got := queue.Drain(); len(got) != 1 {
		t.Fatalf("drain = %d messages, want 1", len(got))
	}
	if !queue.HasItems() {
		t.Fatal("queue is empty, want the second message still queued")
	}

	queue.SetMode(QueueAll)
	if got := queue.Drain(); len(got) != 1 {
		t.Fatalf("drain = %d messages, want the remaining one", len(got))
	}
	if queue.HasItems() {
		t.Fatal("queue still holds messages after draining everything")
	}
}

// A prompt runs to completion, the transcript ends with the answer, and the
// agent is idle afterwards.
func TestAgentPromptFinishesAPlainTurn(t *testing.T) {
	stream := &scriptedStream{responses: []AssistantMessage{textMessage("hi there")}}
	agent := NewAgent(AgentOptions{StreamFn: stream.stream})

	var events []string
	agent.Subscribe(func(_ context.Context, event AgentEvent) error {
		events = append(events, string(event.Type))
		return nil
	})

	if err := agent.PromptText(context.Background(), "hello"); err != nil {
		t.Fatalf("prompt: %v", err)
	}

	messages := agent.Messages()
	if len(messages) != 2 {
		t.Fatalf("messages = %d, want the prompt and the answer", len(messages))
	}
	answer, ok := messages[1].(AssistantMessage)
	if !ok {
		t.Fatalf("second message = %T, want an AssistantMessage", messages[1])
	}
	if text, ok := answer.Content[0].(TextContent); !ok || text.Text != "hi there" {
		t.Fatalf("answer = %#v", answer.Content)
	}
	if agent.State().IsStreaming {
		t.Fatal("isStreaming = true after the run finished")
	}
	if !contains(events, "agent_end") {
		t.Fatalf("events = %v, want agent_end", events)
	}
}

// A steering message queued while the agent works is injected before the next
// model call, which is what makes mid-run correction possible.
func TestAgentInjectsASteeringMessageDuringARun(t *testing.T) {
	tool := &fakeTool{name: "bash", result: AgentToolResult{Content: ContentList{TextContent{Text: "ok"}}}}
	stream := &scriptedStream{responses: []AssistantMessage{
		toolCallMessage("bash", `{"command":"ls"}`),
		textMessage("adjusted"),
	}}
	agent := NewAgent(AgentOptions{StreamFn: stream.stream, InitialState: &AgentInitialState{Tools: []AgentTool{tool}}})

	steered := false
	agent.Subscribe(func(_ context.Context, event AgentEvent) error {
		if event.Type == EventTurnEnd && !steered {
			steered = true
			agent.Steer(userText("wait, use -la"))
		}
		return nil
	})

	if err := agent.PromptText(context.Background(), "list files"); err != nil {
		t.Fatalf("prompt: %v", err)
	}

	if !steered {
		t.Fatal("the run never reached a turn end, so steering was not exercised")
	}
	if stream.calls != 2 {
		t.Fatalf("model calls = %d, want the answer after the steering message", stream.calls)
	}

	found := false
	for _, message := range agent.Messages() {
		if user, ok := message.(UserMessage); ok {
			if text, ok := user.Content.(UserText); ok && text == "wait, use -la" {
				found = true
			}
		}
	}
	if !found {
		t.Fatal("the steering message is not in the transcript")
	}
}

// blockingStream waits until the run is cancelled, which is how a hanging
// provider behaves.
type blockingStream struct {
	ctx  context.Context
	once sync.Once
}

func (s *blockingStream) Next() (AssistantStreamEvent, error) {
	<-s.ctx.Done()
	return AssistantStreamEvent{}, s.ctx.Err()
}

func (s *blockingStream) Close() error {
	s.once.Do(func() {})
	return nil
}

// An abort ends the run and leaves an aborted assistant message in the
// transcript, so a retry can continue from it.
func TestAgentAbortRecordsAnAbortedMessage(t *testing.T) {
	agent := NewAgent(AgentOptions{StreamFn: func(ctx context.Context, _ ModelRef, _ []Message, _ StreamOptions) (AssistantEventStream, error) {
		return &blockingStream{ctx: ctx}, nil
	}})

	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = agent.PromptText(context.Background(), "hello")
	}()

	// Give the run a moment to start, then abort it.
	time.Sleep(20 * time.Millisecond)
	agent.Abort()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("prompt did not return after abort")
	}

	messages := agent.Messages()
	if len(messages) == 0 {
		t.Fatal("no messages recorded for the aborted run")
	}
	last, ok := messages[len(messages)-1].(AssistantMessage)
	if !ok {
		t.Fatalf("last message = %T, want an AssistantMessage", messages[len(messages)-1])
	}
	if last.StopReason != StopAborted {
		t.Fatalf("stopReason = %q, want aborted", last.StopReason)
	}
	if last.ErrorMessage == "" {
		t.Fatal("errorMessage is empty, want the cancellation recorded")
	}
}

// A failure inside the run becomes a transcript message rather than a returned
// error, which keeps a retry a plain Continue.
func TestAgentRecordsAFailureAsAMessage(t *testing.T) {
	agent := NewAgent(AgentOptions{StreamFn: func(context.Context, ModelRef, []Message, StreamOptions) (AssistantEventStream, error) {
		return nil, errors.New("provider is down")
	}})

	if err := agent.PromptText(context.Background(), "hello"); err != nil {
		t.Fatalf("prompt returned an error, want the failure recorded: %v", err)
	}

	messages := agent.Messages()
	last, ok := messages[len(messages)-1].(AssistantMessage)
	if !ok {
		t.Fatalf("last message = %T, want an AssistantMessage", messages[len(messages)-1])
	}
	if last.StopReason != StopError {
		t.Fatalf("stopReason = %q, want error", last.StopReason)
	}
	if !strings.Contains(last.ErrorMessage, "provider is down") {
		t.Fatalf("errorMessage = %q, want the provider's failure", last.ErrorMessage)
	}
	if state := agent.State(); state.ErrorMessage == "" {
		t.Fatal("state.errorMessage is empty, want the failure visible to the UI")
	}
}

// Continuing from an assistant message falls back to a queued steering message,
// exactly as pi does, so a retry never has to rebuild the prompt.
func TestAgentContinueFromAssistantDrainsTheSteeringQueue(t *testing.T) {
	stream := &scriptedStream{responses: []AssistantMessage{textMessage("retried")}}
	agent := NewAgent(AgentOptions{StreamFn: stream.stream})

	// A transcript that ends in an assistant message is where a failure leaves it.
	agent.mu.Lock()
	agent.messages = append(agent.messages,
		userText("hello"),
		AssistantMessage{Content: ContentList{TextContent{Text: ""}}, StopReason: StopError, ErrorMessage: "boom", Timestamp: 2},
	)
	agent.mu.Unlock()
	agent.Steer(userText("try again"))

	if err := agent.Continue(context.Background()); err != nil {
		t.Fatalf("continue: %v", err)
	}

	if stream.calls != 1 {
		t.Fatalf("model calls = %d, want the queued steering message to start a run", stream.calls)
	}
	if agent.HasQueuedMessages() {
		t.Fatal("the steering queue still holds the message that was drained")
	}
}

// Reset keeps the replayed system baseline and drops the conversation.
func TestAgentResetKeepsTheSystemBaseline(t *testing.T) {
	stream := &scriptedStream{responses: []AssistantMessage{textMessage("ok")}}
	agent := NewAgent(AgentOptions{
		StreamFn:      stream.stream,
		InitialState:  &AgentInitialState{SystemPrompt: "you are helpful"},
	})

	if err := agent.PromptText(context.Background(), "hello"); err != nil {
		t.Fatalf("prompt: %v", err)
	}
	if err := agent.Reset(); err != nil {
		t.Fatalf("reset: %v", err)
	}

	messages := agent.Messages()
	if len(messages) != 1 {
		t.Fatalf("messages after reset = %d, want only the system baseline", len(messages))
	}
	system, ok := messages[0].(SystemMessage)
	if !ok || system.Content != "you are helpful" {
		t.Fatalf("baseline = %#v", messages[0])
	}
}

// A second prompt while one is running is refused, which keeps one writer on
// the transcript at a time.
func TestAgentRefusesASecondPrompt(t *testing.T) {
	release := make(chan struct{})
	agent := NewAgent(AgentOptions{StreamFn: func(ctx context.Context, _ ModelRef, _ []Message, _ StreamOptions) (AssistantEventStream, error) {
		return &gatedStream{ctx: ctx, release: release}, nil
	}})

	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = agent.PromptText(context.Background(), "first")
	}()

	time.Sleep(20 * time.Millisecond)
	err := agent.PromptText(context.Background(), "second")
	if err == nil {
		t.Fatal("a second prompt was accepted while the first was running")
	}

	close(release)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("the first prompt never finished")
	}
}

// gatedStream answers once released.
type gatedStream struct {
	ctx     context.Context
	release chan struct{}
	sent    bool
}

func (s *gatedStream) Next() (AssistantStreamEvent, error) {
	if s.sent {
		return AssistantStreamEvent{}, io.EOF
	}
	select {
	case <-s.release:
		s.sent = true
		message := textMessage("done")
		return AssistantStreamEvent{Type: "done", Message: &message}, nil
	case <-s.ctx.Done():
		return AssistantStreamEvent{}, s.ctx.Err()
	}
}

func (s *gatedStream) Close() error { return nil }
