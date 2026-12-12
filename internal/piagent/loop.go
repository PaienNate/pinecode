package piagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// This file is a port of pi-agent-core's agent-loop.ts. The shape is kept: the
// two nested loops, the four turn hooks, the message events around every entry,
// and the tool batch that stops the rest of its calls when the user speaks.
//
// Two things differ, both because Go has no AbortSignal and no AsyncIterable:
//
//   - Cancellation is a context.Context, checked where pi checks signal.aborted.
//   - A model response is an iterator (AssistantEventStream.Next), so the loop
//     decides when to pull and a cancelled turn cannot leave a sender blocked.

// AgentEventSink receives the loop's events as they happen.
type AgentEventSink func(event AgentEvent) error

// AgentStream is the push-based result of AgentLoop: events as they happen, then
// the messages the run produced.
//
// pi returns an EventStream with the same two channels of information. Events is
// closed when the run ends, so a reader can drain it and then read Result.
type AgentStream struct {
	events   chan AgentEvent
	result   chan streamResult
	done     chan struct{}
	closeOne sync.Once
}

type streamResult struct {
	messages []AgentMessage
	err      error
}

func newAgentStream() *AgentStream {
	return &AgentStream{
		events: make(chan AgentEvent, 32),
		result: make(chan streamResult, 1),
		done:   make(chan struct{}),
	}
}

// Events yields lifecycle events until the run ends.
func (s *AgentStream) Events() <-chan AgentEvent { return s.events }

// Result blocks until the run ends and returns its messages.
func (s *AgentStream) Result() ([]AgentMessage, error) {
	out := <-s.result
	s.result <- out
	return out.messages, out.err
}

// Wait blocks until the run has ended, without reading the result.
func (s *AgentStream) Wait() { <-s.done }

func (s *AgentStream) push(event AgentEvent) error {
	select {
	case s.events <- event:
		return nil
	case <-s.done:
		return context.Canceled
	}
}

func (s *AgentStream) end(messages []AgentMessage, err error) {
	s.closeOne.Do(func() {
		close(s.events)
		s.result <- streamResult{messages: messages, err: err}
		close(s.done)
	})
}

// AgentLoop starts a run with a new prompt.
//
// The prompt joins the context and every event about it is emitted, which is
// what makes a sent message appear in the transcript immediately.
func AgentLoop(ctx context.Context, prompts []AgentMessage, agentContext AgentContext, config AgentLoopConfig, streamFn StreamFn) *AgentStream {
	stream := newAgentStream()
	go func() {
		messages, err := RunAgentLoop(ctx, prompts, agentContext, config, stream.push, streamFn)
		stream.end(messages, err)
	}()
	return stream
}

// AgentLoopContinue resumes from the current context without adding a prompt.
//
// It is how a retry works: the context already ends in a user or tool-result
// message, so no prompt has to be rebuilt.
func AgentLoopContinue(ctx context.Context, agentContext AgentContext, config AgentLoopConfig, streamFn StreamFn) (*AgentStream, error) {
	if err := validateContinue(agentContext); err != nil {
		return nil, err
	}

	stream := newAgentStream()
	go func() {
		messages, err := RunAgentLoopContinue(ctx, agentContext, config, stream.push, streamFn)
		stream.end(messages, err)
	}()
	return stream, nil
}

// RunAgentLoop runs one loop over a new prompt and returns the messages it added.
func RunAgentLoop(
	ctx context.Context,
	prompts []AgentMessage,
	agentContext AgentContext,
	config AgentLoopConfig,
	emit AgentEventSink,
	streamFn StreamFn,
) ([]AgentMessage, error) {
	initialMessages := declareToolChanges(agentContext, prompts)
	newMessages := make([]AgentMessage, 0, len(initialMessages))
	newMessages = append(newMessages, initialMessages...)

	currentContext := agentContext
	currentContext.Messages = append(append([]AgentMessage{}, agentContext.Messages...), initialMessages...)

	if err := emit(AgentEvent{Type: EventAgentStart}); err != nil {
		return newMessages, err
	}
	if err := emit(AgentEvent{Type: EventTurnStart}); err != nil {
		return newMessages, err
	}
	for _, message := range initialMessages {
		if err := emit(AgentEvent{Type: EventMessageStart, Message: message}); err != nil {
			return newMessages, err
		}
		if err := emit(AgentEvent{Type: EventMessageEnd, Message: message}); err != nil {
			return newMessages, err
		}
	}

	resolved := streamFn
	if resolved == nil {
		resolved = DefaultStreamFn()
	}
	if err := runLoop(ctx, &currentContext, &newMessages, config, emit, resolved); err != nil {
		return newMessages, err
	}
	return newMessages, nil
}

// RunAgentLoopContinue runs one loop from the current context.
func RunAgentLoopContinue(
	ctx context.Context,
	agentContext AgentContext,
	config AgentLoopConfig,
	emit AgentEventSink,
	streamFn StreamFn,
) ([]AgentMessage, error) {
	if err := validateContinue(agentContext); err != nil {
		return nil, err
	}

	newMessages := make([]AgentMessage, 0, 8)
	currentContext := agentContext

	if err := emit(AgentEvent{Type: EventAgentStart}); err != nil {
		return newMessages, err
	}
	if err := emit(AgentEvent{Type: EventTurnStart}); err != nil {
		return newMessages, err
	}

	resolved := streamFn
	if resolved == nil {
		resolved = DefaultStreamFn()
	}
	if err := runLoop(ctx, &currentContext, &newMessages, config, emit, resolved); err != nil {
		return newMessages, err
	}
	return newMessages, nil
}

// validateContinue rejects a context a provider would reject anyway.
//
// pi cannot check this before the request because convertToLlm runs once per
// turn; the role check is what it can see from the log alone.
func validateContinue(agentContext AgentContext) error {
	if len(agentContext.Messages) == 0 {
		return errors.New("cannot continue: no messages in context")
	}
	if agentContext.Messages[len(agentContext.Messages)-1].Role() == "assistant" {
		return errors.New("cannot continue from message role: assistant")
	}
	return nil
}

// runLoop is the loop pi's README describes as "an LLM plus tools plus a loop".
//
// Outer loop: restarts when a follow-up message arrives after the agent would
// have stopped. Inner loop: keeps going while the model asks for tools, or while
// someone is waiting to speak.
func runLoop(
	ctx context.Context,
	currentContext *AgentContext,
	newMessages *[]AgentMessage,
	config AgentLoopConfig,
	emit AgentEventSink,
	streamFunction StreamFn,
) error {
	var lastCompletedTurn *AgentTurnContext
	explicitContinuation := false
	overflowRecovered := false
	steps := 0
	pendingMessages, err := readMessages(config.GetSteeringMessages)
	if err != nil {
		return err
	}

	for {
		hasMoreToolCalls := true

		for hasMoreToolCalls || len(pendingMessages) > 0 {
			var preparedMessages []AgentMessage
			if lastCompletedTurn != nil {
				update, err := runPrepareNextTurn(ctx, config, *lastCompletedTurn)
				if err != nil {
					return err
				}
				if update != nil {
					if update.Context != nil {
						*currentContext = *update.Context
					}
					preparedMessages = update.Messages
					applyTurnUpdate(&config, update)
				}

				// Preparation can be long-running (compaction, for one). Pick up
				// steering queued while it ran, but only when the earlier poll
				// returned nothing: otherwise one-at-a-time mode would deliver two
				// messages in this turn.
				if len(pendingMessages) == 0 {
					pendingMessages, err = readMessages(config.GetSteeringMessages)
					if err != nil {
						return err
					}
				}
				if err := emit(AgentEvent{Type: EventTurnStart}); err != nil {
					return err
				}
			}

			queued := append(append([]AgentMessage{}, preparedMessages...), pendingMessages...)
			for _, message := range declareToolChanges(*currentContext, queued) {
				if err := emit(AgentEvent{Type: EventMessageStart, Message: message}); err != nil {
					return err
				}
				if err := emit(AgentEvent{Type: EventMessageEnd, Message: message}); err != nil {
					return err
				}
				currentContext.Messages = append(currentContext.Messages, message)
				*newMessages = append(*newMessages, message)
			}
			pendingMessages = nil

			if config.PrepareRequest != nil {
				update, err := config.PrepareRequest(ctx, PrepareRequestContext{
					Context:       *currentContext,
					Model:         config.Model,
					ThinkingLevel: thinkingLevel(config),
				})
				if err != nil {
					return err
				}
				if update != nil {
					if update.Context != nil {
						*currentContext = *update.Context
					}
					applyTurnUpdate(&config, update)
				}
			}

			if config.MaxSteps > 0 && steps >= config.MaxSteps {
				return fmt.Errorf("agent loop reached maximum step limit (%d)", config.MaxSteps)
			}
			steps++

			message, started, err := streamAssistantResponse(ctx, currentContext, config, emit, streamFunction)
			if err != nil {
				// A provider that refused the request for its size is not a dead
				// end: the context can be shortened once and the step retried.
				if recovery, ok := recoverFromOverflow(ctx, config, *currentContext, *newMessages, err, &overflowRecovered); ok {
					if started {
						// Close the open streaming message as an empty pending placeholder
						// so subscribers see a balanced MessageStart/MessageEnd without
						// persisting a ghost StopError row after the compaction boundary.
						aborted := AssistantMessage{
							API:        config.Model.API,
							Provider:   config.Model.Provider,
							Model:      config.Model.ID,
							StopReason: StopPending,
							Timestamp:  time.Now().UnixMilli(),
						}
						_ = emit(AgentEvent{Type: EventMessageEnd, Message: aborted})
					}
					*currentContext = *recovery
					lastCompletedTurn = nil
					// Keep the inner loop alive even when this step was triggered by
					// steering (which cleared pendingMessages with hasMoreToolCalls=false).
					hasMoreToolCalls = true
					continue
				}
				return err
			}
			*newMessages = append(*newMessages, message)

			if message.Aborted() || message.StopReason == StopError {
				turn := AgentTurnContext{
					Message:     message,
					ToolResults: []AgentMessage{},
					Context:     *currentContext,
					NewMessages: *newMessages,
				}
				if err := runFinishTurn(ctx, config, turn); err != nil {
					return err
				}
				if err := emit(AgentEvent{Type: EventTurnEnd, Message: message, ToolResults: []AgentMessage{}}); err != nil {
					return err
				}
				return emit(AgentEvent{Type: EventAgentEnd, Messages: *newMessages})
			}

			toolCalls := message.ToolCalls()
			var toolResults []AgentMessage
			hasMoreToolCalls = false

			if len(toolCalls) > 0 {
				// A "length" stop means the output was cut off by the token limit,
				// so every call in this message may carry truncated arguments. Fail
				// them all rather than execute a call whose arguments merely happen
				// to parse.
				var batch toolCallBatch
				if message.StopReason == StopLength {
					batch, err = failToolCallsFromTruncatedMessage(ctx, toolCalls, emit)
				} else {
					batch, err = executeToolCalls(ctx, *currentContext, message, config, emit)
				}
				if err != nil {
					return err
				}
				toolResults = batch.messages
				hasMoreToolCalls = !batch.terminate

				for _, result := range toolResults {
					currentContext.Messages = append(currentContext.Messages, result)
					*newMessages = append(*newMessages, result)
				}
			}

			turn := AgentTurnContext{
				Message:     message,
				ToolResults: toolResults,
				Context:     *currentContext,
				NewMessages: *newMessages,
			}
			lastCompletedTurn = &turn
			decision, err := finishTurnDecision(ctx, config, turn)
			if err != nil {
				return err
			}
			if err := emit(AgentEvent{Type: EventTurnEnd, Message: message, ToolResults: toolResults}); err != nil {
				return err
			}

			if ctx.Err() != nil {
				return emit(AgentEvent{Type: EventAgentEnd, Messages: *newMessages})
			}

			if decision != nil && decision.End {
				return emit(AgentEvent{Type: EventAgentEnd, Messages: *newMessages})
			}

			explicitContinuation = decision != nil
			pendingMessages, err = readMessages(config.GetSteeringMessages)
			if err != nil {
				return err
			}
			if hasMoreToolCalls || len(pendingMessages) > 0 {
				explicitContinuation = false
			}
		}

		// The agent would stop here. A follow-up message keeps it going instead.
		followUp, err := readMessages(config.GetFollowUpMessages)
		if err != nil {
			return err
		}
		if len(followUp) > 0 {
			explicitContinuation = false
			pendingMessages = followUp
			continue
		}

		// No queued message asked for it, so fulfil a continuation decision with
		// one context-only turn.
		if explicitContinuation {
			explicitContinuation = false
			continue
		}

		break
	}

	return emit(AgentEvent{Type: EventAgentEnd, Messages: *newMessages})
}

// readMessages reads a message source, tolerating an absent one.
func readMessages(source MessageSource) ([]AgentMessage, error) {
	if source == nil {
		return nil, nil
	}
	return source()
}

func thinkingLevel(config AgentLoopConfig) string {
	if config.Options.ThinkingLevel == "" {
		return "off"
	}
	return config.Options.ThinkingLevel
}

func applyTurnUpdate(config *AgentLoopConfig, update *AgentLoopTurnUpdate) {
	if update.Model != nil {
		config.Model = *update.Model
	}
	if update.ThinkingLevel != nil {
		if *update.ThinkingLevel == "off" {
			config.Options.ThinkingLevel = ""
		} else {
			config.Options.ThinkingLevel = *update.ThinkingLevel
		}
	}
}

func runPrepareNextTurn(ctx context.Context, config AgentLoopConfig, turn AgentTurnContext) (*AgentLoopTurnUpdate, error) {
	if config.PrepareNextTurn == nil {
		return nil, nil
	}
	return config.PrepareNextTurn(ctx, turn)
}

// recoverFromOverflow asks the configured hook to shorten the context after a
// provider refused the request for its size.
//
// It answers true with the context to retry with, and false when the error is
// not an overflow, the hook is unset, or the one recovery of this run is
// already spent. A hook that fails answers false, so the original error is what
// the caller sees.
func recoverFromOverflow(
	ctx context.Context,
	config AgentLoopConfig,
	current AgentContext,
	newMessages []AgentMessage,
	err error,
	used *bool,
) (*AgentContext, bool) {
	if *used || config.RecoverOverflow == nil {
		return nil, false
	}

	var overflows ContextOverflowError
	if !errors.As(err, &overflows) || !overflows.ContextOverflow() {
		return nil, false
	}

	*used = true
	update, recoverErr := config.RecoverOverflow(ctx, AgentTurnContext{
		Context:     current,
		NewMessages: newMessages,
	})
	if recoverErr != nil || update == nil || update.Context == nil {
		return nil, false
	}

	return update.Context, true
}

func runFinishTurn(ctx context.Context, config AgentLoopConfig, turn AgentTurnContext) error {
	_, err := finishTurnDecision(ctx, config, turn)
	return err
}

func finishTurnDecision(ctx context.Context, config AgentLoopConfig, turn AgentTurnContext) (*AgentTurnDecision, error) {
	if config.FinishTurn == nil {
		return nil, nil
	}
	return config.FinishTurn(ctx, turn)
}

// declareToolChanges states the tool loadout change to the model.
//
// The transcript's system messages declare what the model may call, while the
// context's tools are what the runtime can execute. Before each request the
// difference becomes toolsAdded and toolsRemoved on a system message, so a
// replayed transcript always yields exactly the executable set.
func declareToolChanges(agentContext AgentContext, pendingMessages []AgentMessage) []AgentMessage {
	systemIndex := -1
	for i := len(pendingMessages) - 1; i >= 0; i-- {
		if pendingMessages[i].Role() == "system" {
			systemIndex = i
			break
		}
	}

	var pending *SystemMessage
	if systemIndex >= 0 && systemIndex < len(pendingMessages) {
		if system, ok := pendingMessages[systemIndex].(SystemMessage); ok {
			pending = &system
		}
	}

	baseline := pendingMessages
	if pending != nil {
		baseline = make([]AgentMessage, len(pendingMessages))
		copy(baseline, pendingMessages)
		baseline[systemIndex] = withToolChanges(*pending, toolStateChanges{})
	}

	// The committed declaration lives in the transcript, not only in the pending
	// batch: pi reads getCurrentTools([...context.messages, ...baseline]), and
	// without the context every turn would re-announce the same tools.
	committed := make([]AgentMessage, 0, len(agentContext.Messages)+len(baseline))
	committed = append(committed, agentContext.Messages...)
	committed = append(committed, baseline...)
	changes := toolStateChangesBetween(committed, agentContext.Tools)
	unchanged := len(changes.added) == 0 && len(changes.removed) == 0

	if pending != nil {
		// Keep the caller's own message when it already declares no change.
		if unchanged && len(pending.ToolsAdded) == 0 && len(pending.ToolsRemoved) == 0 {
			return pendingMessages
		}
		out := make([]AgentMessage, len(baseline))
		copy(out, baseline)
		out[systemIndex] = withToolChanges(*pending, changes)
		return out
	}
	if unchanged {
		return pendingMessages
	}

	update := withToolChanges(SystemMessage{Content: "", Timestamp: time.Now().UnixMilli()}, changes)
	insertIndex := 0
	for _, message := range pendingMessages {
		if message.Role() != "system" {
			break
		}
		insertIndex++
	}

	out := make([]AgentMessage, 0, len(pendingMessages)+1)
	out = append(out, pendingMessages[:insertIndex]...)
	out = append(out, update)
	out = append(out, pendingMessages[insertIndex:]...)
	return out
}

// toolStateChanges is the difference between declared and executable tools.
type toolStateChanges struct {
	added   []string
	removed []string
}

// withToolChanges copies a system message with its tool fields replaced.
func withToolChanges(message SystemMessage, changes toolStateChanges) SystemMessage {
	message.ToolsAdded = changes.added
	message.ToolsRemoved = changes.removed
	return message
}

// toolStateChangesBetween compares the executable tools with the declaration a
// transcript has committed so far.
func toolStateChangesBetween(messages []AgentMessage, tools []AgentTool) toolStateChanges {
	committed := map[string]struct{}{}
	order := []string{}
	for _, message := range messages {
		system, ok := message.(SystemMessage)
		if !ok {
			continue
		}
		for _, name := range system.ToolsAdded {
			if _, seen := committed[name]; !seen {
				order = append(order, name)
			}
			committed[name] = struct{}{}
		}
		for _, name := range system.ToolsRemoved {
			if _, ok := committed[name]; !ok {
				continue
			}
			delete(committed, name)
			// A removed tool also leaves the declaration order. Keeping it there
			// made every later step and every later turn announce the same
			// removal again, and each announcement is persisted and replayed, so
			// the transcript grew by a system message per step forever.
			for index := range order {
				if order[index] == name {
					order = append(order[:index], order[index+1:]...)
					break
				}
			}
		}
	}

	executable := make([]string, 0, len(tools))
	executableSet := map[string]struct{}{}
	for _, tool := range tools {
		if _, seen := executableSet[tool.Name()]; seen {
			continue
		}
		executableSet[tool.Name()] = struct{}{}
		executable = append(executable, tool.Name())
	}

	var changes toolStateChanges
	for _, name := range executable {
		if _, declared := committed[name]; !declared {
			changes.added = append(changes.added, name)
		}
	}
	for _, name := range order {
		if _, still := executableSet[name]; !still {
			changes.removed = append(changes.removed, name)
		}
	}
	return changes
}

// streamAssistantResponse is the one place the log becomes a provider request.
//
// It applies the context transform, converts with ConvertToLlm, resolves the key,
// and then forwards every delta to the sink while keeping the partial message as
// the newest log entry, so the context is always the current state.
func streamAssistantResponse(
	ctx context.Context,
	currentContext *AgentContext,
	config AgentLoopConfig,
	emit AgentEventSink,
	streamFunction StreamFn,
) (AssistantMessage, bool, error) {
	messages := currentContext.Messages
	if config.TransformContext != nil {
		transformed, err := config.TransformContext(messages)
		if err != nil {
			return AssistantMessage{}, false, err
		}
		messages = transformed
	}

	llmMessages, err := config.ConvertToLlm(messages)
	if err != nil {
		return AssistantMessage{}, false, err
	}

	apiKey := config.Options.APIKey
	if config.GetAPIKey != nil {
		resolved, keyErr := config.GetAPIKey(config.Model.Provider)
		if keyErr != nil {
			return AssistantMessage{}, false, keyErr
		}
		if resolved != "" {
			apiKey = resolved
		}
	}

	options := config.Options
	options.APIKey = apiKey
	// The toolbox travels with the request, never with the transcript.
	options.Tools = currentContext.Tools

	response, err := streamFunction(ctx, config.Model, llmMessages, options)
	if err != nil {
		return AssistantMessage{}, false, err
	}
	defer response.Close()

	var partial *AssistantMessage
	addedPartial := false

	for {
		event, nextErr := response.Next()
		if errors.Is(nextErr, io.EOF) {
			break
		}
		if nextErr != nil {
			return AssistantMessage{}, addedPartial, nextErr
		}

		switch event.Type {
		case "start":
			if event.Partial != nil {
				partial = event.Partial
				currentContext.Messages = append(currentContext.Messages, *partial)
				addedPartial = true
				if err := emit(AgentEvent{Type: EventMessageStart, Message: *partial}); err != nil {
					return AssistantMessage{}, addedPartial, err
				}
			}
		case "text_start", "text_delta", "text_end",
			"thinking_start", "thinking_delta", "thinking_end",
			"toolcall_start", "toolcall_delta", "toolcall_end":
			if partial == nil {
				continue
			}
			if event.Partial != nil {
				partial = event.Partial
			} else {
				applyPartialDelta(partial, event)
			}
			currentContext.Messages[len(currentContext.Messages)-1] = *partial
			// A delta is the first thing a reader sees, so it is forwarded even
			// though the adapter restates the whole message only at the start. The
			// current partial rides along so a subscriber can resolve a block by
			// its index without holding the message itself.
			event.Partial = partial
			if err := emit(AgentEvent{
				Type:                  EventMessageUpdate,
				AssistantMessageEvent: &event,
				Message:               *partial,
			}); err != nil {
				return AssistantMessage{}, addedPartial, err
			}
		case "agent_tool":
			if partial == nil {
				continue
			}
			event.Partial = partial
			if err := emit(AgentEvent{
				Type:                  EventMessageUpdate,
				AssistantMessageEvent: &event,
				Message:               *partial,
			}); err != nil {
				return AssistantMessage{}, addedPartial, err
			}
		case "done", "error":
			final, err := finalMessage(event, partial, config)
			if err != nil {
				return AssistantMessage{}, addedPartial, err
			}
			if addedPartial {
				currentContext.Messages[len(currentContext.Messages)-1] = final
			} else {
				currentContext.Messages = append(currentContext.Messages, final)
				if err := emit(AgentEvent{Type: EventMessageStart, Message: final}); err != nil {
					return AssistantMessage{}, true, err
				}
			}
			if err := emit(AgentEvent{Type: EventMessageEnd, Message: final}); err != nil {
				return AssistantMessage{}, true, err
			}
			return final, true, nil
		}
	}

	if cause := context.Cause(ctx); cause != nil {
		return AssistantMessage{}, addedPartial, cause
	}
	if partial != nil {
		return AssistantMessage{}, addedPartial, fmt.Errorf("model stream ended before the final message: %w", io.ErrUnexpectedEOF)
	}
	return AssistantMessage{}, addedPartial, fmt.Errorf("stream ended without a message: %w", io.ErrUnexpectedEOF)
}

// applyPartialDelta folds a stream delta into partial when the adapter did not
// attach an updated snapshot, so mid-stream aborts preserve streamed text and
// reasoning instead of persisting an empty placeholder.
func applyPartialDelta(partial *AssistantMessage, event AssistantStreamEvent) {
	if partial == nil || event.ContentIndex < 0 {
		return
	}
	idx := event.ContentIndex
	ensureIndex := func(defaultBlock Content) {
		for len(partial.Content) <= idx {
			partial.Content = append(partial.Content, defaultBlock)
		}
	}
	switch event.Type {
	case "text_start":
		ensureIndex(TextContent{})
		partial.Content[idx] = TextContent{}
	case "text_delta":
		ensureIndex(TextContent{})
		cur, _ := partial.Content[idx].(TextContent)
		cur.Text += event.Delta
		partial.Content[idx] = cur
	case "text_end":
		ensureIndex(TextContent{})
		if event.Content != "" {
			partial.Content[idx] = TextContent{Text: event.Content}
		}
	case "thinking_start":
		ensureIndex(ThinkingContent{})
		partial.Content[idx] = ThinkingContent{}
	case "thinking_delta":
		ensureIndex(ThinkingContent{})
		cur, _ := partial.Content[idx].(ThinkingContent)
		cur.Thinking += event.Delta
		partial.Content[idx] = cur
	case "thinking_end":
		ensureIndex(ThinkingContent{})
		if event.Content != "" {
			partial.Content[idx] = ThinkingContent{Thinking: event.Content}
		}
	case "toolcall_start":
		ensureIndex(ToolCall{})
		if event.ToolCall != nil {
			partial.Content[idx] = *event.ToolCall
		} else {
			partial.Content[idx] = ToolCall{}
		}
	case "toolcall_delta":
		ensureIndex(ToolCall{})
		cur, _ := partial.Content[idx].(ToolCall)
		if event.ToolCall != nil {
			if event.ToolCall.ID != "" {
				cur.ID = event.ToolCall.ID
			}
			if event.ToolCall.Name != "" {
				cur.Name = event.ToolCall.Name
			}
		}
		if event.Delta != "" {
			cur.Arguments = append(cur.Arguments, event.Delta...)
		}
		partial.Content[idx] = cur
	case "toolcall_end":
		ensureIndex(ToolCall{})
		if event.ToolCall != nil {
			partial.Content[idx] = *event.ToolCall
		}
	}
}

// finalMessage records the thinking level the loop asked for on the response.
func finalMessage(event AssistantStreamEvent, partial *AssistantMessage, config AgentLoopConfig) (AssistantMessage, error) {
	switch {
	case event.Message != nil:
		return sanitizeAssistantMessage(*event.Message), nil
	case partial != nil:
		return sanitizeAssistantMessage(*partial), nil
	default:
		return AssistantMessage{}, errors.New("stream ended without a message")
	}
}

// stripIncompleteToolCalls removes tool call blocks from an interrupted or
// failed streaming assistant message so persisting it never leaves dangling
// tool_use blocks without matching tool_result rows in session history.
func stripIncompleteToolCalls(message AssistantMessage) AssistantMessage {
	if len(message.Content) == 0 {
		return message
	}
	hasCalls := false
	for _, block := range message.Content {
		if _, ok := block.(ToolCall); ok {
			hasCalls = true
			break
		}
	}
	if !hasCalls {
		return message
	}
	filtered := make(ContentList, 0, len(message.Content))
	for _, block := range message.Content {
		if _, ok := block.(ToolCall); ok {
			continue
		}
		filtered = append(filtered, block)
	}
	message.Content = filtered
	return message
}

// sanitizeAssistantMessage replaces any malformed ToolCall.Arguments JSON
// (for instance from an interrupted delta stream) with "{}" so persisting or
// marshaling the message never fails.
func sanitizeAssistantMessage(message AssistantMessage) AssistantMessage {
	if len(message.Content) == 0 {
		return message
	}
	copied := false
	for i, block := range message.Content {
		tc, ok := block.(ToolCall)
		if !ok {
			continue
		}
		if len(tc.Arguments) > 0 && json.Valid(tc.Arguments) {
			continue
		}
		if !copied {
			next := make(ContentList, len(message.Content))
			copy(next, message.Content)
			message.Content = next
			copied = true
		}
		tc.Arguments = json.RawMessage("{}")
		message.Content[i] = tc
	}
	return message
}

// failToolCallsFromTruncatedMessage fails every call of a message that hit the
// output limit.
//
// Streamed arguments are salvaged by a best-effort JSON parser, so a truncated
// message can produce calls whose arguments parse and validate but are silently
// incomplete. None of them is safe to run; each becomes an error so the model can
// re-issue it with complete arguments.
func failToolCallsFromTruncatedMessage(ctx context.Context, toolCalls []ToolCall, emit AgentEventSink) (toolCallBatch, error) {
	messages := make([]AgentMessage, 0, len(toolCalls))
	for _, toolCall := range toolCalls {
		if err := emit(AgentEvent{
			Type:       EventToolExecutionStart,
			ToolCallID: toolCall.ID,
			ToolName:   toolCall.Name,
			Args:       toolCall.Arguments,
		}); err != nil {
			return toolCallBatch{}, err
		}

		outcome := AgentToolCallOutcome{
			ToolCall: toolCall,
			Result: createErrorToolResult(fmt.Sprintf(
				"Tool call %q was not executed: the response hit the output token limit, so its arguments may be truncated. Re-issue the tool call with complete arguments.",
				toolCall.Name,
			)),
			IsError: true,
		}
		if err := emitToolExecutionEnd(emit, outcome); err != nil {
			return toolCallBatch{}, err
		}
		result := createToolResultMessage(outcome)
		if err := emitToolResultMessage(emit, result); err != nil {
			return toolCallBatch{}, err
		}
		messages = append(messages, result)
	}
	return toolCallBatch{messages: messages, terminate: false}, nil
}

// toolCallBatch is what one assistant message's tool calls produced.
type toolCallBatch struct {
	messages  []AgentMessage
	terminate bool
}

// executeToolCalls runs the calls of one assistant message.
func executeToolCalls(
	ctx context.Context,
	currentContext AgentContext,
	assistantMessage AssistantMessage,
	config AgentLoopConfig,
	emit AgentEventSink,
) (toolCallBatch, error) {
	toolCalls := assistantMessage.ToolCalls()
	if config.ToolExecution == ToolExecutionSequential || len(toolCalls) <= 1 {
		return executeToolCallsSequential(ctx, currentContext, assistantMessage, toolCalls, config, emit)
	}

	effects := make([]ToolEffect, len(toolCalls))
	for i, toolCall := range toolCalls {
		effects[i] = resolveToolEffect(currentContext.Tools, toolCall)
	}

	canOverlap := false
	for i := 0; i < len(effects) && !canOverlap; i++ {
		for j := i + 1; j < len(effects); j++ {
			if !effectsConflict(effects[i], effects[j]) {
				canOverlap = true
				break
			}
		}
	}
	if !canOverlap {
		return executeToolCallsSequential(ctx, currentContext, assistantMessage, toolCalls, config, emit)
	}
	return executeToolCallsParallel(ctx, currentContext, assistantMessage, toolCalls, effects, config, emit)
}

func resolveToolEffect(tools []AgentTool, call ToolCall) ToolEffect {
	for _, candidate := range tools {
		if candidate.Name() != call.Name {
			continue
		}
		if declarer, ok := candidate.(EffectDeclarer); ok {
			eff := declarer.DeclareEffect(call.Arguments)
			if eff.Kind != "" {
				return eff
			}
		}
		if candidate.ExecutionMode() == ToolExecutionSequential {
			return ToolEffect{Kind: ToolEffectExec}
		}
		return ToolEffect{Kind: ToolEffectRead}
	}
	return ToolEffect{Kind: ToolEffectExec}
}

func effectsConflict(a, b ToolEffect) bool {
	if a.Kind == ToolEffectExec || b.Kind == ToolEffectExec {
		return true
	}
	if a.Kind == ToolEffectRead && b.Kind == ToolEffectRead {
		return false
	}
	// At least one side is ToolEffectWrite (and neither is Exec).
	if a.Global || b.Global {
		return true
	}
	if (a.Kind == ToolEffectWrite && len(a.Paths) == 0) || (b.Kind == ToolEffectWrite && len(b.Paths) == 0) {
		return true
	}
	if (a.Kind == ToolEffectRead && len(a.Paths) == 0) || (b.Kind == ToolEffectRead && len(b.Paths) == 0) {
		return false
	}
	return pathsOverlap(a.Paths, b.Paths)
}

func pathsOverlap(xs, ys []string) bool {
	for _, x := range xs {
		nx := normalizeEffectPath(x)
		if nx == "" {
			return true
		}
		for _, y := range ys {
			ny := normalizeEffectPath(y)
			if ny == "" {
				return true
			}
			if nx == ny || strings.HasPrefix(nx, ny+"/") || strings.HasPrefix(ny, nx+"/") {
				return true
			}
		}
	}
	return false
}

func normalizeEffectPath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	cleaned := filepath.Clean(p)
	if resolved, err := filepath.EvalSymlinks(cleaned); err == nil {
		cleaned = resolved
	} else if parentResolved, pErr := filepath.EvalSymlinks(filepath.Dir(cleaned)); pErr == nil {
		cleaned = filepath.Join(parentResolved, filepath.Base(cleaned))
	}
	return filepath.ToSlash(cleaned)
}

// executeToolCallsSequential prepares, runs and finalizes each call before the
// next one starts.
func executeToolCallsSequential(
	ctx context.Context,
	currentContext AgentContext,
	assistantMessage AssistantMessage,
	toolCalls []ToolCall,
	config AgentLoopConfig,
	emit AgentEventSink,
) (toolCallBatch, error) {
	finalized := make([]AgentToolCallOutcome, 0, len(toolCalls))
	messages := make([]AgentMessage, 0, len(toolCalls))

	for _, toolCall := range toolCalls {
		if err := emit(AgentEvent{
			Type:       EventToolExecutionStart,
			ToolCallID: toolCall.ID,
			ToolName:   toolCall.Name,
			Args:       toolCall.Arguments,
		}); err != nil {
			return toolCallBatch{}, err
		}

		outcome, err := runOneToolCall(ctx, currentContext, assistantMessage, toolCall, config, emit)
		if err != nil {
			return toolCallBatch{}, err
		}

		if err := emitToolExecutionEnd(emit, outcome); err != nil {
			return toolCallBatch{}, err
		}
		result := createToolResultMessage(outcome)
		if err := emitToolResultMessage(emit, result); err != nil {
			return toolCallBatch{}, err
		}
		finalized = append(finalized, outcome)
		messages = append(messages, result)
	}

	return toolCallBatch{messages: messages, terminate: shouldTerminateToolBatch(finalized)}, nil
}

// executeToolCallsParallel prepares sequentially, then runs non-conflicting
// calls concurrently according to their declared effect/path dependencies and
// emits final tool result messages in original call order.
func executeToolCallsParallel(
	ctx context.Context,
	currentContext AgentContext,
	assistantMessage AssistantMessage,
	toolCalls []ToolCall,
	effects []ToolEffect,
	config AgentLoopConfig,
	emit AgentEventSink,
) (toolCallBatch, error) {
	outcomes := make([]AgentToolCallOutcome, len(toolCalls))
	errs := make([]error, len(toolCalls))
	done := make([]chan struct{}, len(toolCalls))
	for i := range done {
		done[i] = make(chan struct{})
	}

	var wg sync.WaitGroup
	defer wg.Wait()
	for index, toolCall := range toolCalls {
		if err := emit(AgentEvent{
			Type:       EventToolExecutionStart,
			ToolCallID: toolCall.ID,
			ToolName:   toolCall.Name,
			Args:       toolCall.Arguments,
		}); err != nil {
			for k := index; k < len(done); k++ {
				close(done[k])
			}
			return toolCallBatch{}, err
		}

		// Preparation is sequential, exactly as pi does it: the hooks decide in
		// the order the model asked, and only execution overlaps.
		prepared, immediate, err := prepareToolCall(ctx, currentContext, assistantMessage, toolCall, config)
		if err != nil {
			for k := index; k < len(done); k++ {
				close(done[k])
			}
			return toolCallBatch{}, err
		}
		if immediate != nil {
			outcome := *immediate
			if err := emitToolExecutionEnd(emit, outcome); err != nil {
				for k := index; k < len(done); k++ {
					close(done[k])
				}
				return toolCallBatch{}, err
			}
			outcomes[index] = outcome
			close(done[index])
			continue
		}

		var deps []<-chan struct{}
		for prev := range index {
			if effectsConflict(effects[prev], effects[index]) {
				deps = append(deps, done[prev])
			}
		}

		wg.Add(1)
		go func(index int, toolCall ToolCall, prepared *preparedToolCall, deps []<-chan struct{}) {
			defer wg.Done()
			defer close(done[index])
			defer func() {
				if r := recover(); r != nil {
					outcome := AgentToolCallOutcome{
						ToolCall: toolCall,
						Result:   createErrorToolResult(fmt.Sprintf("tool %s panicked: %v", toolCall.Name, r)),
						IsError:  true,
					}
					errs[index] = emitToolExecutionEnd(emit, outcome)
					outcomes[index] = outcome
				}
			}()
			for _, dep := range deps {
				select {
				case <-dep:
				case <-ctx.Done():
				}
			}
			if ctx.Err() != nil {
				outcome := AgentToolCallOutcome{
					ToolCall: toolCall,
					Result:   createErrorToolResult("Operation aborted"),
					IsError:  true,
				}
				errs[index] = emitToolExecutionEnd(emit, outcome)
				outcomes[index] = outcome
				return
			}
			outcome, err := executePreparedToolCall(ctx, currentContext, assistantMessage, *prepared, config, emit)
			if err != nil {
				errs[index] = err
				return
			}
			if err := emitToolExecutionEnd(emit, outcome); err != nil {
				errs[index] = err
				return
			}
			outcomes[index] = outcome
		}(index, toolCall, prepared, deps)
	}
	wg.Wait()

	for _, err := range errs {
		if err != nil {
			return toolCallBatch{}, err
		}
	}

	messages := make([]AgentMessage, 0, len(outcomes))
	for _, outcome := range outcomes {
		result := createToolResultMessage(outcome)
		if err := emitToolResultMessage(emit, result); err != nil {
			return toolCallBatch{}, err
		}
		messages = append(messages, result)
	}

	return toolCallBatch{messages: messages, terminate: shouldTerminateToolBatch(outcomes)}, nil
}

// shouldTerminateToolBatch reports whether every call asked the loop to stop.
func shouldTerminateToolBatch(outcomes []AgentToolCallOutcome) bool {
	if len(outcomes) == 0 {
		return false
	}
	for _, outcome := range outcomes {
		if !outcome.Result.Terminate {
			return false
		}
	}
	return true
}

// preparedToolCall is a call that passed validation and the before hook.
type preparedToolCall struct {
	toolCall ToolCall
	tool     AgentTool
	args     json.RawMessage
}

// runOneToolCall prepares, executes and finalizes a call, emitting a start and
// an end for it.
func runOneToolCall(
	ctx context.Context,
	currentContext AgentContext,
	assistantMessage AssistantMessage,
	toolCall ToolCall,
	config AgentLoopConfig,
	emit AgentEventSink,
) (AgentToolCallOutcome, error) {
	prepared, immediate, err := prepareToolCall(ctx, currentContext, assistantMessage, toolCall, config)
	if err != nil {
		return AgentToolCallOutcome{}, err
	}
	if immediate != nil {
		return *immediate, nil
	}
	return executePreparedToolCall(ctx, currentContext, assistantMessage, *prepared, config, emit)
}

// prepareToolCall validates the arguments and consults the before hook.
//
// A refusal, an unknown tool, a validation failure and an abort all come back as
// an immediate error outcome, so no call is ever left without a result.
func prepareToolCall(
	ctx context.Context,
	currentContext AgentContext,
	assistantMessage AssistantMessage,
	toolCall ToolCall,
	config AgentLoopConfig,
) (*preparedToolCall, *AgentToolCallOutcome, error) {
	// Once aborted, skip preparation and the hooks; callers still record this
	// result, so no call is left without one.
	if ctx.Err() != nil {
		outcome := AgentToolCallOutcome{
			ToolCall: toolCall,
			Result:   createErrorToolResult("Operation aborted"),
			IsError:  true,
		}
		return nil, &outcome, nil //nolint:nilerr // an aborted call is reported to the model as an error result
	}

	var tool AgentTool
	for _, candidate := range currentContext.Tools {
		if candidate.Name() == toolCall.Name {
			tool = candidate
			break
		}
	}
	if tool == nil {
		outcome := AgentToolCallOutcome{
			ToolCall: toolCall,
			Result:   createErrorToolResult(fmt.Sprintf("Tool %s not found", toolCall.Name)),
			IsError:  true,
		}
		return nil, &outcome, nil
	}

	preparedCall := toolCall
	if raw := tool.PrepareArguments(toolCall.Arguments); raw != nil {
		preparedCall.Arguments = raw
	}

	args := preparedCall.Arguments
	var err error
	if config.Validate != nil {
		args, err = config.Validate.Validate(tool.Parameters(), preparedCall.Arguments)
		if err != nil {
			outcome := AgentToolCallOutcome{
				ToolCall: toolCall,
				Result:   createErrorToolResult(err.Error()),
				IsError:  true,
			}
			return nil, &outcome, nil
		}
	}

	if config.BeforeToolCall != nil {
		decision, err := config.BeforeToolCall(ctx, BeforeToolCallContext{
			AssistantMessage: assistantMessage,
			ToolCall:         toolCall,
			Args:             args,
			Context:          currentContext,
		})
		if err != nil {
			outcome := AgentToolCallOutcome{
				ToolCall: toolCall,
				Result:   createErrorToolResult(err.Error()),
				IsError:  true,
			}
			return nil, &outcome, nil
		}
		if ctx.Err() != nil {
			outcome := AgentToolCallOutcome{
				ToolCall: toolCall,
				Result:   createErrorToolResult("Operation aborted"),
				IsError:  true,
			}
			return nil, &outcome, nil //nolint:nilerr // an aborted call is reported to the model as an error result
		}
		if decision.Block {
			reason := decision.Reason
			if reason == "" {
				reason = "Tool execution was blocked"
			}
			result := createErrorToolResult(reason)
			result.Terminate = decision.Terminate
			outcome := AgentToolCallOutcome{ToolCall: toolCall, Result: result, IsError: true}
			return nil, &outcome, nil
		}
	}

	return &preparedToolCall{toolCall: preparedCall, tool: tool, args: args}, nil, nil
}

// executePreparedToolCall runs a validated call and times it.
func executePreparedToolCall(
	ctx context.Context,
	currentContext AgentContext,
	assistantMessage AssistantMessage,
	prepared preparedToolCall,
	config AgentLoopConfig,
	emit AgentEventSink,
) (AgentToolCallOutcome, error) {
	startedAt := time.Now()
	elapsed := func() *int64 {
		ms := time.Since(startedAt).Milliseconds()
		return &ms
	}

	var updates sync.WaitGroup
	var updateErrs []error
	var lock sync.Mutex
	accepting := true

	onUpdate := func(partial AgentToolResult) {
		lock.Lock()
		if !accepting {
			lock.Unlock()
			return
		}
		updates.Add(1)
		lock.Unlock()

		go func() {
			defer updates.Done()
			defer func() {
				if r := recover(); r != nil {
					lock.Lock()
					updateErrs = append(updateErrs, fmt.Errorf("tool %s update panicked: %v", prepared.toolCall.Name, r))
					lock.Unlock()
				}
			}()
			if err := emit(AgentEvent{
				Type:          EventToolExecutionUpdate,
				ToolCallID:    prepared.toolCall.ID,
				ToolName:      prepared.toolCall.Name,
				Args:          prepared.toolCall.Arguments,
				PartialResult: mustMarshal(partial),
			}); err != nil {
				lock.Lock()
				updateErrs = append(updateErrs, err)
				lock.Unlock()
			}
		}()
	}

	var result AgentToolResult
	var err error
	func() {
		defer func() {
			if r := recover(); r != nil {
				err = fmt.Errorf("tool %s panicked: %v", prepared.toolCall.Name, r)
			}
		}()
		result, err = prepared.tool.Execute(ctx, prepared.toolCall, prepared.args, onUpdate)
	}()

	lock.Lock()
	accepting = false
	lock.Unlock()
	updates.Wait()

	duration := elapsed()
	if err != nil {
		return AgentToolCallOutcome{ //nolint:nilerr // tool execution errors are returned to the model as an error tool result
			ToolCall:   prepared.toolCall,
			Result:     createErrorToolResult(err.Error()),
			IsError:    true,
			DurationMs: duration,
		}, nil
	}
	if len(updateErrs) > 0 {
		return AgentToolCallOutcome{}, updateErrs[0]
	}

	return finalizeExecutedToolCall(ctx, currentContext, assistantMessage, prepared, AgentToolCallOutcome{
		ToolCall:   prepared.toolCall,
		Result:     result,
		IsError:    result.IsError,
		DurationMs: duration,
	}, config)
}

// finalizeExecutedToolCall runs the after hook, which may rewrite the result.
func finalizeExecutedToolCall(
	ctx context.Context,
	currentContext AgentContext,
	assistantMessage AssistantMessage,
	prepared preparedToolCall,
	executed AgentToolCallOutcome,
	config AgentLoopConfig,
) (AgentToolCallOutcome, error) {
	result := executed.Result
	isError := executed.IsError

	if config.AfterToolCall != nil {
		decision, err := config.AfterToolCall(ctx, AfterToolCallContext{
			AssistantMessage: assistantMessage,
			ToolCall:         prepared.toolCall,
			Args:             prepared.args,
			Result:           result,
			IsError:          isError,
			Context:          currentContext,
		})
		if err != nil {
			result = createErrorToolResult(err.Error())
			isError = true
		} else {
			if decision.Content != nil {
				result.Content = decision.Content
			}
			if len(decision.Details) > 0 {
				result.Details = decision.Details
			}
			if decision.IsError != nil {
				isError = *decision.IsError
			}
			if decision.Terminate != nil {
				result.Terminate = *decision.Terminate
			}
		}
	}

	return AgentToolCallOutcome{
		ToolCall: prepared.toolCall,
		Result:   result,
		IsError:  isError,
		// The duration measured by the executor survives the hook.
		DurationMs: executed.DurationMs,
	}, nil
}

// RunToolCall runs one call through the same steps a model-issued call takes:
// argument preparation, validation, the before hook, execution and the after
// hook. It emits no events and adds no messages.
//
// A tool that calls another tool uses this, so the hooks — a permission check,
// above all — apply to those calls too.
func RunToolCall(ctx context.Context, agentContext AgentContext, assistantMessage AssistantMessage, toolCall ToolCall, config AgentLoopConfig, onUpdate ToolUpdateFunc) (AgentToolCallOutcome, error) {
	prepared, immediate, err := prepareToolCall(ctx, agentContext, assistantMessage, toolCall, config)
	if err != nil {
		return AgentToolCallOutcome{}, err
	}
	if immediate != nil {
		return *immediate, nil
	}

	sink := emitDiscard
	if onUpdate != nil {
		sink = func(event AgentEvent) error {
			if event.Type == EventToolExecutionUpdate {
				var partial AgentToolResult
				if err := json.Unmarshal(event.PartialResult, &partial); err == nil {
					onUpdate(partial)
				}
			}
			return nil
		}
	}

	return executePreparedToolCall(ctx, agentContext, assistantMessage, *prepared, config, sink)
}

// createErrorToolResult is how pi hands a failure to the model.
func createErrorToolResult(message string) AgentToolResult {
	return AgentToolResult{
		Content: ContentList{TextContent{Text: message}},
		Details: json.RawMessage(`{}`),
	}
}

func emitToolExecutionEnd(emit AgentEventSink, outcome AgentToolCallOutcome) error {
	return emit(AgentEvent{
		Type:       EventToolExecutionEnd,
		ToolCallID: outcome.ToolCall.ID,
		ToolName:   outcome.ToolCall.Name,
		Args:       outcome.ToolCall.Arguments,
		Result:     mustMarshal(outcome.Result),
		IsError:    outcome.IsError,
	})
}

func createToolResultMessage(outcome AgentToolCallOutcome) ToolResultMessage {
	return ToolResultMessage{
		ToolCallID: outcome.ToolCall.ID,
		ToolName:   outcome.ToolCall.Name,
		Content:    outcome.Result.Content,
		Details:    outcome.Result.Details,
		IsError:    outcome.IsError,
		Timestamp:  time.Now().UnixMilli(),
		DurationMs: outcome.DurationMs,
	}
}

func emitToolResultMessage(emit AgentEventSink, message ToolResultMessage) error {
	if err := emit(AgentEvent{Type: EventMessageStart, Message: message}); err != nil {
		return err
	}
	return emit(AgentEvent{Type: EventMessageEnd, Message: message})
}

func mustMarshal(value any) json.RawMessage {
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil
	}
	return encoded
}

func emitDiscard(AgentEvent) error { return nil }

// ToolCalls returns the tool calls of an assistant message, in model order.
func (m AssistantMessage) ToolCalls() []ToolCall {
	calls := make([]ToolCall, 0, len(m.Content))
	for _, block := range m.Content {
		if call, ok := block.(ToolCall); ok {
			calls = append(calls, call)
		}
	}
	return calls
}
