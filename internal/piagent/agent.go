package piagent

import (
	"context"
	"errors"
	"sync"
	"time"
)

// This file is a port of pi-agent-core's agent.ts.
//
// The split is the same one pi makes: the loop (loop.go) is stateless work,
// and Agent is the stateful wrapper — it owns the transcript, reduces the
// loop's events into state, awaits its listeners, and exposes the two queues
// that let a user speak while the agent is working.
//
// The queues are the interesting part. Steering joins the context between tool
// calls; a follow-up waits until the agent would otherwise stop. Both drain
// either everything at once or one message at a time, because a user who typed
// three corrections wants each answered, not only the last one.

// defaultConvertToLlm keeps the roles a provider understands.
//
// It is pi's default and, in practice, the late-conversion boundary: everything
// else in the log (notices, artifacts, branch markers) never reaches a model.
func defaultConvertToLlm(messages []AgentMessage) ([]Message, error) {
	out := make([]Message, 0, len(messages))
	for _, message := range messages {
		switch message.Role() {
		case "system", "user", "assistant", "toolResult":
			if providerMessage, ok := message.(Message); ok {
				out = append(out, providerMessage)
			}
		}
	}
	return out, nil
}

// emptyUsage is the accounting of a failed response.
func emptyUsage() Usage { return Usage{} }

// defaultModel is used until a caller picks one, so a run cannot panic on a
// zero model.
func defaultModel() ModelRef {
	return ModelRef{ID: "unknown", Provider: "unknown", API: "unknown"}
}

// PendingMessageQueue holds messages waiting for a drain point.
type PendingMessageQueue struct {
	mu       sync.Mutex
	messages []AgentMessage
	mode     QueueMode
}

// NewPendingMessageQueue builds a queue with the given drain mode.
func NewPendingMessageQueue(mode QueueMode) *PendingMessageQueue {
	if mode == "" {
		mode = QueueOneAtATime
	}
	return &PendingMessageQueue{mode: mode}
}

// Mode is how many messages a drain takes.
func (q *PendingMessageQueue) Mode() QueueMode {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.mode
}

// SetMode changes how many messages a drain takes.
func (q *PendingMessageQueue) SetMode(mode QueueMode) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.mode = mode
}

// Enqueue adds a message to the back of the queue.
func (q *PendingMessageQueue) Enqueue(message AgentMessage) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.messages = append(q.messages, message)
}

// HasItems reports whether anything is waiting.
func (q *PendingMessageQueue) HasItems() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.messages) > 0
}

// Peek returns what a drain would take, without taking it.
func (q *PendingMessageQueue) Peek() []AgentMessage {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.peekLocked()
}

func (q *PendingMessageQueue) peekLocked() []AgentMessage {
	if q.mode == QueueAll {
		out := make([]AgentMessage, len(q.messages))
		copy(out, q.messages)
		return out
	}
	if len(q.messages) == 0 {
		return nil
	}
	return []AgentMessage{q.messages[0]}
}

// Drain takes what a drain would take and removes it.
func (q *PendingMessageQueue) Drain() []AgentMessage {
	q.mu.Lock()
	defer q.mu.Unlock()
	drained := q.peekLocked()
	q.messages = q.messages[len(drained):]
	return drained
}

// Clear drops everything queued.
func (q *PendingMessageQueue) Clear() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.messages = nil
}

// AgentInitialState is what an agent starts with. A system prompt and the tools
// become the leading system message unless the messages already start with one.
type AgentInitialState struct {
	SystemPrompt  string
	Model         ModelRef
	ThinkingLevel string
	Tools         []AgentTool
	Messages      []AgentMessage
}

// AgentState is a snapshot of an agent.
type AgentState struct {
	SystemPrompt     string
	Model            ModelRef
	ThinkingLevel    string
	Tools            []AgentTool
	Messages         []AgentMessage
	IsStreaming      bool
	StreamingMessage AgentMessage
	PendingToolCalls []string
	ErrorMessage     string
}

// AgentOptions configure an Agent. Only InitialState and StreamFn matter at the
// start; everything else is a hook the loop calls.
type AgentOptions struct {
	SteeringSource, FollowUpSource MessageSource
	InitialState                   *AgentInitialState
	ConvertToLlm                   ConvertToLlm
	TransformContext               TransformContext
	// StreamFn is the provider seam. When nil the default one is used.
	StreamFn StreamFn
	// GetAPIKey is read per request, so an expired token is refreshed.
	GetAPIKey       func(provider string) (string, error)
	BeforeToolCall  func(ctx context.Context, call BeforeToolCallContext) (BeforeToolCallResult, error)
	AfterToolCall   func(ctx context.Context, call AfterToolCallContext) (AfterToolCallResult, error)
	FinishTurn      FinishTurn
	PrepareRequest  PrepareRequest
	PrepareNextTurn PrepareNextTurn
	// RecoverOverflow runs once when a provider refuses the request as larger
	// than its window. It shortens the context; the step is then retried.
	RecoverOverflow OverflowRecovery
	Validate        ArgumentValidator

	SteeringMode  QueueMode
	FollowUpMode  QueueMode
	SessionID     string
	ToolExecution ToolExecutionMode
	MaxSteps      int
}

// activeRun is the run in flight, if any.
type activeRun struct {
	cancel context.CancelFunc
	done   chan struct{}
}

// Agent is the stateful wrapper around the loop.
type Agent struct {
	steeringSource, followUpSource MessageSource
	mu                             sync.Mutex

	model         ModelRef
	thinkingLevel string
	tools         []AgentTool
	messages      []AgentMessage

	isStreaming      bool
	streamingMessage AgentMessage
	pendingToolCalls map[string]struct{}
	errorMessage     string

	listeners       []agentListener
	nextListenerID  uint64
	steeringQueue   *PendingMessageQueue
	followUpQueue   *PendingMessageQueue
	convertToLlm    ConvertToLlm
	transformCtx    TransformContext
	streamFn        StreamFn
	getAPIKey       func(provider string) (string, error)
	beforeToolCall  func(ctx context.Context, call BeforeToolCallContext) (BeforeToolCallResult, error)
	afterToolCall   func(ctx context.Context, call AfterToolCallContext) (AfterToolCallResult, error)
	finishTurn      FinishTurn
	prepareRequest  PrepareRequest
	prepareNextTurn PrepareNextTurn
	recoverOverflow OverflowRecovery
	validate        ArgumentValidator
	sessionID       string
	toolExecution   ToolExecutionMode
	maxSteps        int

	run *activeRun
}

// NewAgent builds an agent from its options.
func NewAgent(options AgentOptions) *Agent {
	initial := AgentInitialState{}
	if options.InitialState != nil {
		initial = *options.InitialState
	}

	model := initial.Model
	if model.ID == "" && model.Provider == "" {
		model = defaultModel()
	}
	thinkingLevel := initial.ThinkingLevel
	if thinkingLevel == "" {
		thinkingLevel = "off"
	}
	toolExecution := options.ToolExecution
	if toolExecution == "" {
		// pi's default: calls of one message run together unless a tool insists
		// on running alone.
		toolExecution = ToolExecutionParallel
	}
	convertToLlm := options.ConvertToLlm
	if convertToLlm == nil {
		convertToLlm = defaultConvertToLlm
	}
	streamFn := options.StreamFn
	if streamFn == nil {
		streamFn = DefaultStreamFn()
	}

	agent := &Agent{
		steeringSource: options.SteeringSource, followUpSource: options.FollowUpSource,
		model:            model,
		thinkingLevel:    thinkingLevel,
		tools:            append([]AgentTool{}, initial.Tools...),
		messages:         append([]AgentMessage{}, initial.Messages...),
		pendingToolCalls: map[string]struct{}{},
		steeringQueue:    NewPendingMessageQueue(options.SteeringMode),
		followUpQueue:    NewPendingMessageQueue(options.FollowUpMode),
		convertToLlm:     convertToLlm,
		transformCtx:     options.TransformContext,
		streamFn:         streamFn,
		getAPIKey:        options.GetAPIKey,
		beforeToolCall:   options.BeforeToolCall,
		afterToolCall:    options.AfterToolCall,
		finishTurn:       options.FinishTurn,
		prepareRequest:   options.PrepareRequest,
		prepareNextTurn:  options.PrepareNextTurn,
		recoverOverflow:  options.RecoverOverflow,
		validate:         options.Validate,
		sessionID:        options.SessionID,
		toolExecution:    toolExecution,
		maxSteps:         options.MaxSteps,
	}

	// A system prompt and a tool loadout become the leading declaration, unless
	// the caller already supplied one.
	if len(agent.messages) == 0 || agent.messages[0].Role() != "system" {
		if initial.SystemPrompt != "" || len(agent.tools) > 0 {
			system := SystemMessage{Content: initial.SystemPrompt, Timestamp: time.Now().UnixMilli()}
			for _, tool := range agent.tools {
				system.ToolsAdded = append(system.ToolsAdded, tool.Name())
			}
			agent.messages = append([]AgentMessage{system}, agent.messages...)
		}
	}

	return agent
}

// agentListener pairs a subscriber callback with a stable id for safe removal.
type agentListener struct {
	id uint64
	fn func(ctx context.Context, event AgentEvent) error
}

// Subscribe registers a listener for lifecycle events.
//
// Listeners are awaited in subscription order, which is what lets a caller
// persist a message before the next event is processed.
func (a *Agent) Subscribe(listener func(ctx context.Context, event AgentEvent) error) func() {
	a.mu.Lock()
	a.nextListenerID++
	id := a.nextListenerID
	a.listeners = append(a.listeners, agentListener{id: id, fn: listener})
	a.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			a.mu.Lock()
			defer a.mu.Unlock()
			for i, entry := range a.listeners {
				if entry.id == id {
					a.listeners = append(a.listeners[:i], a.listeners[i+1:]...)
					break
				}
			}
		})
	}
}

// State returns a snapshot of the agent.
func (a *Agent) State() AgentState {
	a.mu.Lock()
	defer a.mu.Unlock()

	pending := make([]string, 0, len(a.pendingToolCalls))
	for id := range a.pendingToolCalls {
		pending = append(pending, id)
	}

	return AgentState{
		SystemPrompt:     a.systemPromptLocked(),
		Model:            a.model,
		ThinkingLevel:    a.thinkingLevel,
		Tools:            append([]AgentTool{}, a.tools...),
		Messages:         append([]AgentMessage{}, a.messages...),
		IsStreaming:      a.isStreaming,
		StreamingMessage: a.streamingMessage,
		PendingToolCalls: pending,
		ErrorMessage:     a.errorMessage,
	}
}

// Messages returns the transcript.
func (a *Agent) Messages() []AgentMessage {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]AgentMessage{}, a.messages...)
}

// SetModel swaps the model the next request goes to.
func (a *Agent) SetModel(model ModelRef) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.model = model
}

// SetThinkingLevel sets the reasoning effort of the next request.
func (a *Agent) SetThinkingLevel(level string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if level == "" {
		level = "off"
	}
	a.thinkingLevel = level
}

// SetTools replaces the tool loadout; the loop announces the difference before
// the next request.
func (a *Agent) SetTools(tools []AgentTool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.tools = append([]AgentTool{}, tools...)
}

// SteeringMode is how many steering messages a drain takes.
func (a *Agent) SteeringMode() QueueMode { return a.steeringQueue.Mode() }

// SetSteeringMode changes how many steering messages a drain takes.
func (a *Agent) SetSteeringMode(mode QueueMode) { a.steeringQueue.SetMode(mode) }

// FollowUpMode is how many follow-up messages a drain takes.
func (a *Agent) FollowUpMode() QueueMode { return a.followUpQueue.Mode() }

// SetFollowUpMode changes how many follow-up messages a drain takes.
func (a *Agent) SetFollowUpMode(mode QueueMode) { a.followUpQueue.SetMode(mode) }

// Steer queues a message for the next point between tool calls.
func (a *Agent) Steer(message AgentMessage) { a.steeringQueue.Enqueue(message) }

// FollowUp queues a message for after the agent would otherwise stop.
func (a *Agent) FollowUp(message AgentMessage) { a.followUpQueue.Enqueue(message) }

// ClearSteeringQueue drops queued steering messages.
func (a *Agent) ClearSteeringQueue() { a.steeringQueue.Clear() }

// ClearFollowUpQueue drops queued follow-up messages.
func (a *Agent) ClearFollowUpQueue() { a.followUpQueue.Clear() }

// ClearQueues drops both queues.
func (a *Agent) ClearQueues() {
	a.ClearSteeringQueue()
	a.ClearFollowUpQueue()
}

// HasQueuedMessages reports whether either queue holds anything.
func (a *Agent) HasQueuedMessages() bool {
	return a.steeringQueue.HasItems() || a.followUpQueue.HasItems()
}

// PeekQueuedMessages previews what the next drain would take.
func (a *Agent) PeekQueuedMessages() []AgentMessage {
	if steering := a.steeringQueue.Peek(); len(steering) > 0 {
		return steering
	}
	return a.followUpQueue.Peek()
}

// WaitForIdle blocks until the run in flight, and its listeners, finish.
func (a *Agent) WaitForIdle() {
	a.mu.Lock()
	run := a.run
	a.mu.Unlock()
	if run == nil {
		return
	}
	<-run.done
}

// Abort cancels the run in flight. The cancellation becomes an aborted assistant
// message in the transcript, so a retry can resume from it.
func (a *Agent) Abort() {
	a.mu.Lock()
	run := a.run
	a.mu.Unlock()
	if run != nil {
		run.cancel()
	}
}

// Reset clears the conversation and the queues but keeps the replayed system
// prompt and tool baseline.
func (a *Agent) Reset() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.run != nil {
		return errors.New("agent is already processing; wait for completion before resetting")
	}

	baseline := a.systemPromptMessageLocked()
	a.messages = nil
	if baseline != nil {
		a.messages = []AgentMessage{*baseline}
	}
	a.isStreaming = false
	a.streamingMessage = nil
	a.pendingToolCalls = map[string]struct{}{}
	a.errorMessage = ""
	a.steeringQueue.Clear()
	a.followUpQueue.Clear()
	return nil
}

// Prompt starts a run with one or more messages.
//
// It returns once the run is finished. A failure inside the run does not come
// back as an error: like pi, it becomes an assistant message with the failure
// recorded, which is what makes a retry a plain Continue.
func (a *Agent) Prompt(ctx context.Context, messages ...AgentMessage) error {
	if len(messages) == 0 {
		return errors.New("prompt: no messages")
	}

	a.mu.Lock()
	if a.run != nil {
		a.mu.Unlock()
		return errors.New("agent is already processing a prompt; use Steer or FollowUp to queue messages, or wait for completion")
	}
	a.mu.Unlock()

	return a.runWithLifecycle(ctx, func(runCtx context.Context) error {
		_, err := RunAgentLoop(runCtx, messages, a.contextSnapshot(), a.loopConfig(false), a.sinkFor(runCtx), a.streamFn)
		return err
	})
}

// PromptText is the common case: one user message of plain text.
func (a *Agent) PromptText(ctx context.Context, text string) error {
	return a.Prompt(ctx, UserMessage{
		Content:   UserText(text),
		Timestamp: time.Now().UnixMilli(),
	})
}

// Continue resumes from the current transcript. The last message must be a user
// or tool-result message; from an assistant message it falls back to a queued
// steering or follow-up message, exactly as pi does.
func (a *Agent) Continue(ctx context.Context) error {
	a.mu.Lock()
	if a.run != nil {
		a.mu.Unlock()
		return errors.New("agent is already processing; wait for completion before continuing")
	}
	last := AgentMessage(nil)
	if len(a.messages) > 0 {
		last = a.messages[len(a.messages)-1]
	}
	onlySystem := true
	for _, message := range a.messages {
		if message.Role() != "system" {
			onlySystem = false
			break
		}
	}
	a.mu.Unlock()

	if last == nil || onlySystem {
		return errors.New("no messages to continue from")
	}

	if last.Role() == "assistant" {
		if steering := a.steeringQueue.Drain(); len(steering) > 0 {
			return a.runWithLifecycle(ctx, func(runCtx context.Context) error {
				_, err := RunAgentLoop(runCtx, steering, a.contextSnapshot(), a.loopConfig(true), a.sinkFor(runCtx), a.streamFn)
				return err
			})
		}
		if followUps := a.followUpQueue.Drain(); len(followUps) > 0 {
			return a.runWithLifecycle(ctx, func(runCtx context.Context) error {
				_, err := RunAgentLoop(runCtx, followUps, a.contextSnapshot(), a.loopConfig(false), a.sinkFor(runCtx), a.streamFn)
				return err
			})
		}
		return errors.New("cannot continue from message role: assistant")
	}

	return a.runWithLifecycle(ctx, func(runCtx context.Context) error {
		_, err := RunAgentLoopContinue(runCtx, a.contextSnapshot(), a.loopConfig(false), a.sinkFor(runCtx), a.streamFn)
		return err
	})
}

// contextSnapshot copies the state the loop works on.
func (a *Agent) contextSnapshot() AgentContext {
	a.mu.Lock()
	defer a.mu.Unlock()
	return AgentContext{
		Messages: append([]AgentMessage{}, a.messages...),
		Tools:    append([]AgentTool{}, a.tools...),
	}
}

// loopConfig builds the loop configuration from the agent's options.
func (a *Agent) loopConfig(skipInitialSteeringPoll bool) AgentLoopConfig {
	a.mu.Lock()
	model := a.model
	thinkingLevel := a.thinkingLevel
	a.mu.Unlock()

	options := StreamOptions{}
	if thinkingLevel != "off" {
		options.ThinkingLevel = thinkingLevel
	}

	skipPoll := skipInitialSteeringPoll
	return AgentLoopConfig{
		Model:            model,
		Options:          options,
		ConvertToLlm:     a.convertToLlm,
		TransformContext: a.transformCtx,
		GetAPIKey:        a.getAPIKey,
		BeforeToolCall:   a.beforeToolCall,
		AfterToolCall:    a.afterToolCall,
		FinishTurn:       a.finishTurn,
		PrepareRequest:   a.prepareRequest,
		PrepareNextTurn:  a.prepareNextTurn,
		RecoverOverflow:  a.recoverOverflow,
		Validate:         a.validate,
		ToolExecution:    a.toolExecution,
		MaxSteps:         a.maxSteps,
		GetSteeringMessages: func() ([]AgentMessage, error) {
			if skipPoll {
				skipPoll = false
				return nil, nil
			}
			if a.steeringSource != nil {
				return a.steeringSource()
			}
			return a.steeringQueue.Drain(), nil
		},
		GetFollowUpMessages: func() ([]AgentMessage, error) {
			if a.followUpSource != nil {
				return a.followUpSource()
			}
			return a.followUpQueue.Drain(), nil
		},
	}
}

// runWithLifecycle owns the run: one at a time, cancellable, with state cleared
// afterwards whatever happened.
func (a *Agent) runWithLifecycle(ctx context.Context, executor func(ctx context.Context) error) error {
	a.mu.Lock()
	if a.run != nil {
		a.mu.Unlock()
		return errors.New("agent is already processing")
	}
	runCtx, cancel := context.WithCancel(ctx)
	run := &activeRun{cancel: cancel, done: make(chan struct{})}
	a.run = run

	a.isStreaming = true
	a.streamingMessage = nil
	a.errorMessage = ""
	a.mu.Unlock()

	var runErr error
	func() {
		defer func() {
			if recovered := recover(); recovered != nil {
				runErr = errors.New("agent run panicked")
			}
		}()
		runErr = executor(runCtx)
	}()

	if runErr != nil {
		a.handleRunFailure(runCtx, runErr)
	}

	a.mu.Lock()
	a.isStreaming = false
	a.streamingMessage = nil
	a.pendingToolCalls = map[string]struct{}{}
	a.run = nil
	a.mu.Unlock()

	cancel()
	close(run.done)
	return nil
}

// handleRunFailure records the failure as an assistant message.
//
// pi does this so the error is part of the history: the next attempt sees what
// went wrong instead of starting from a transcript that hides it. When a step
// was already streaming (EventMessageStart already emitted), we settle that
// in-flight message in place rather than opening a second empty assistant row.
func (a *Agent) handleRunFailure(ctx context.Context, failure error) {
	a.mu.Lock()
	model := a.model
	streaming, hasStreaming := a.streamingMessage.(AssistantMessage)
	a.mu.Unlock()

	stopReason := StopError
	if errors.Is(ctx.Err(), context.Canceled) {
		stopReason = StopAborted
	}

	var message AssistantMessage
	if hasStreaming {
		message = stripIncompleteToolCalls(sanitizeAssistantMessage(streaming))
		if message.API == "" {
			message.API = model.API
		}
		if message.Provider == "" {
			message.Provider = model.Provider
		}
		if message.Model == "" {
			message.Model = model.ID
		}
		message.StopReason = stopReason
		message.ErrorMessage = failure.Error()
		message.Timestamp = time.Now().UnixMilli()
	} else {
		message = AssistantMessage{
			Content:      ContentList{TextContent{Text: ""}},
			API:          model.API,
			Provider:     model.Provider,
			Model:        model.ID,
			Usage:        emptyUsage(),
			StopReason:   stopReason,
			ErrorMessage: failure.Error(),
			Timestamp:    time.Now().UnixMilli(),
		}
		_ = a.processEvents(ctx, AgentEvent{Type: EventMessageStart, Message: message})
	}

	_ = a.processEvents(ctx, AgentEvent{Type: EventMessageEnd, Message: message})
	_ = a.processEvents(ctx, AgentEvent{Type: EventTurnEnd, Message: message, ToolResults: []AgentMessage{}})
	_ = a.processEvents(ctx, AgentEvent{Type: EventAgentEnd, Messages: []AgentMessage{message}})
}

// processEvents reduces one loop event into state, then awaits the listeners.
func (a *Agent) processEvents(ctx context.Context, event AgentEvent) error {
	a.mu.Lock()
	switch event.Type {
	case EventMessageStart, EventMessageUpdate:
		a.streamingMessage = event.Message
	case EventMessageEnd:
		a.streamingMessage = nil
		if event.Message != nil {
			a.messages = append(a.messages, event.Message)
		}
	case EventToolExecutionStart:
		a.pendingToolCalls[event.ToolCallID] = struct{}{}
	case EventToolExecutionEnd:
		delete(a.pendingToolCalls, event.ToolCallID)
	case EventTurnEnd:
		if assistant, ok := event.Message.(AssistantMessage); ok && assistant.ErrorMessage != "" {
			a.errorMessage = assistant.ErrorMessage
		}
	case EventAgentEnd:
		a.streamingMessage = nil
	default:
		// Events the projection does not rewrite.
	}
	listeners := append([]agentListener{}, a.listeners...)
	a.mu.Unlock()

	for _, listener := range listeners {
		if err := listener.fn(ctx, event); err != nil {
			return err
		}
	}
	return nil
}

// systemPromptLocked returns the current system prompt text.
func (a *Agent) systemPromptLocked() string {
	if message := a.systemPromptMessageLocked(); message != nil {
		return message.Content
	}
	return ""
}

// systemPromptMessageLocked returns the last system message, which is the
// baseline a reset keeps.
func (a *Agent) systemPromptMessageLocked() *SystemMessage {
	for index := len(a.messages) - 1; index >= 0; index-- {
		if system, ok := a.messages[index].(SystemMessage); ok {
			return &system
		}
	}
	return nil
}

// sinkFor binds the run's context to the event reducer, which is what the loop
// expects of an AgentEventSink.
func (a *Agent) sinkFor(ctx context.Context) AgentEventSink {
	return func(event AgentEvent) error { return a.processEvents(ctx, event) }
}
