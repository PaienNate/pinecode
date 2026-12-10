// Package piagentcoddy wires pi's agent loop to coddy's provider layer.
//
// It is the only package that knows both sides. pi's loop asks for a StreamFn;
// this package answers with one that speaks coddy's internal/llm, so neither
// side learns about the other.
//
// The three things it does:
//
//   - Messages: pi keeps an ordered list of content blocks, coddy keeps a flat
//     Message with Reasoning, Content and ToolCalls. Converting loses the
//     interleaving (text, tool call, more text cannot be expressed), which no
//     provider we have seen produces; everything else round-trips.
//   - Chunks: coddy streams deltas through a callback, pi pulls events. The
//     builder below synthesizes the start/end events pi expects around coddy's
//     deltas. Tool calls need no accumulation here: coddy already reports the
//     named, the argument fragments, and the complete call.
//   - Backpressure: coddy's callback pushes, pi's iterator pulls, so a bounded
//     channel sits between them. Every send selects on cancellation too, or an
//     aborted turn would leave a goroutine blocked on a full channel.
package piagentcoddy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"

	"auth/internal/llm"
	"auth/internal/piagent"
)

// Resolver returns the provider a model belongs to.
//
// It is a function rather than a map so a caller can build the provider from
// its own storage: our rows live in SQLite, and the credentials belong to the
// row rather than to the model name.
type Resolver func(model piagent.ModelRef) (llm.Provider, error)

// NewStreamFn adapts coddy's providers to pi's StreamFn.
func NewStreamFn(resolve Resolver) piagent.StreamFn {
	return func(ctx context.Context, model piagent.ModelRef, messages []piagent.Message, opts piagent.StreamOptions) (piagent.AssistantEventStream, error) {
		provider, err := resolve(model)
		if err != nil {
			return nil, err
		}

		converted, err := ToLLMMessages(messages)
		if err != nil {
			return nil, err
		}

		return newStream(ctx, provider, model, converted, ToLLMTools(opts.Tools), opts), nil
	}
}

// ToLLMTools converts the loop's toolbox into coddy's declarations.
//
// The schema is passed through untouched: ours is already JSON Schema, which is
// what coddy hands the provider.
func ToLLMTools(tools []piagent.AgentTool) []llm.ToolDefinition {
	if len(tools) == 0 {
		return nil
	}

	out := make([]llm.ToolDefinition, 0, len(tools))
	for _, tool := range tools {
		out = append(out, llm.ToolDefinition{
			Name:        tool.Name(),
			Description: tool.Description(),
			InputSchema: tool.Parameters(),
		})
	}
	return out
}

// ToLLMMessages converts a request's messages.
//
// The conversion is deliberately lossy in one direction only: everything pi
// can express reaches coddy, and the only thing coddy cannot hold is the order
// of blocks inside one assistant message (see the package comment).
func ToLLMMessages(messages []piagent.Message) ([]llm.Message, error) {
	out := make([]llm.Message, 0, len(messages))
	var pendingCalls []string
	var pendingImages []llm.ImagePart

	flushPending := func() {
		for _, id := range pendingCalls {
			out = append(out, llm.Message{
				Role:       llm.RoleTool,
				ToolCallID: id,
				Content:    "[tool call aborted or missing result]",
			})
		}
		pendingCalls = nil
		if len(pendingImages) > 0 {
			out = append(out, llm.Message{
				Role:       llm.RoleUser,
				Content:    "Attached image(s) from tool output.",
				ImageParts: pendingImages,
			})
			pendingImages = nil
		}
	}

	for _, message := range messages {
		switch typed := message.(type) {
		case piagent.SystemMessage:
			// A declaration of tool changes carries no text: it exists so the runtime knows
			// which tools a turn may call, and the request's own tool list already says that.
			// Sending it anyway makes an OpenAI-shaped provider reject the whole request with
			// "system message must have content".
			if strings.TrimSpace(typed.Content) == "" {
				continue
			}
			flushPending()
			out = append(out, llm.Message{Role: llm.RoleSystem, Content: typed.Content})

		case piagent.UserMessage:
			flushPending()
			text, images := userParts(typed.Content)
			out = append(out, llm.Message{Role: llm.RoleUser, Content: text, ImageParts: images})

		case piagent.AssistantMessage:
			flushPending()
			converted, err := assistantMessage(typed)
			if err != nil {
				return nil, err
			}
			out = append(out, converted)
			for _, tc := range converted.ToolCalls {
				if tc.ID != "" {
					pendingCalls = append(pendingCalls, tc.ID)
				}
			}

		case piagent.ToolResultMessage:
			if len(pendingCalls) > 0 && typed.ToolCallID != "" {
				filtered := pendingCalls[:0]
				for _, id := range pendingCalls {
					if id != typed.ToolCallID {
						filtered = append(filtered, id)
					}
				}
				pendingCalls = filtered
			}
			text, images := contentParts(typed.Content)
			if len(images) > 0 {
				pendingImages = append(pendingImages, images...)
			}
			out = append(out, llm.Message{
				Role:       llm.RoleTool,
				Content:    text,
				ToolCallID: typed.ToolCallID,
			})

		default:
			return nil, fmt.Errorf("piagentcoddy: unsupported message type %T", message)
		}
	}
	flushPending()

	return out, nil
}

// userParts splits a user body into text and images.
func userParts(content piagent.UserContent) (string, []llm.ImagePart) {
	switch typed := content.(type) {
	case piagent.UserText:
		return string(typed), nil

	case piagent.UserBlocks:
		var text string
		var images []llm.ImagePart
		for _, block := range typed {
			switch part := block.(type) {
			case piagent.TextContent:
				text += part.Text
			case piagent.ImageContent:
				images = append(images, llm.ImagePart{
					DataURL:  fmt.Sprintf("data:%s;base64,%s", part.MIMEType, part.Data),
					MIMEType: part.MIMEType,
				})
			}
		}
		return text, images
	}

	return "", nil
}

// assistantMessage flattens an assistant message into coddy's shape.
func assistantMessage(message piagent.AssistantMessage) (llm.Message, error) {
	var text string
	var reasoning string
	var signature string
	var calls []llm.ToolCall

	for _, block := range message.Content {
		switch part := block.(type) {
		case piagent.TextContent:
			text += part.Text
		case piagent.ThinkingContent:
			reasoning += part.Thinking
			if part.ThinkingSignature != "" {
				signature = part.ThinkingSignature
			}
		case piagent.ToolCall:
			calls = append(calls, llm.ToolCall{
				ID:        part.ID,
				Name:      part.Name,
				InputJSON: string(sanitizeToolCallArgs(string(part.Arguments))),
			})
		default:
			return llm.Message{}, fmt.Errorf("piagentcoddy: unsupported assistant block %T", block)
		}
	}

	return llm.Message{
		Role:               llm.RoleAssistant,
		Content:            text,
		Reasoning:          reasoning,
		ReasoningSignature: signature,
		ToolCalls:          calls,
	}, nil
}

// contentParts extracts text and image parts from a content block list.
func contentParts(content piagent.ContentList) (string, []llm.ImagePart) {
	var text strings.Builder
	var images []llm.ImagePart
	for _, block := range content {
		switch part := block.(type) {
		case piagent.TextContent:
			text.WriteString(part.Text)
		case piagent.ImageContent:
			if part.MIMEType != "" && part.Data != "" {
				images = append(images, llm.ImagePart{
					DataURL:  fmt.Sprintf("data:%s;base64,%s", part.MIMEType, part.Data),
					MIMEType: part.MIMEType,
				})
			}
		}
	}
	return text.String(), images
}

// sanitizeToolCallArgs ensures tool call arguments are valid JSON so marshaling
// AssistantMessage or replaying it to providers never fails on truncated streams.
func sanitizeToolCallArgs(raw string) json.RawMessage {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || !json.Valid([]byte(trimmed)) {
		return json.RawMessage("{}")
	}
	return json.RawMessage(trimmed)
}

// item is one thing the bridge goroutine hands the iterator.
type item struct {
	event piagent.AssistantStreamEvent
	err   error
}

// stream adapts a push callback to a pull iterator.
type stream struct {
	ctx    context.Context
	cancel context.CancelFunc
	items  chan item
	once   sync.Once
	done   bool
}

// newStream starts the provider call in the background.
func newStream(parent context.Context, provider llm.Provider, model piagent.ModelRef, messages []llm.Message, tools []llm.ToolDefinition, opts piagent.StreamOptions) *stream {
	ctx, cancel := context.WithCancel(parent)
	s := &stream{ctx: ctx, cancel: cancel, items: make(chan item, 64)}
	go s.run(provider, model, messages, tools, opts)
	return s
}

// run drives coddy's Stream and translates what it reports.
func (s *stream) run(provider llm.Provider, model piagent.ModelRef, messages []llm.Message, tools []llm.ToolDefinition, opts piagent.StreamOptions) {
	defer close(s.items)

	builder := newBuilder(model, s.send)

	response, err := provider.Stream(s.ctx, messages, tools, builder.chunk)
	if err != nil {
		s.send(item{err: overflowError{err: err}})
		return
	}

	if response == nil || (response.Content == "" && response.Reasoning == "" && len(response.ToolCalls) == 0) {
		s.send(item{err: errors.New("provider returned an empty response")})
		return
	}
	builder.finish(response)
}

// overflowError marks a provider refusal the loop may recover from.
//
// The loop cannot import the provider layer, so the classification is stamped
// here, where the concrete error is still in hand, and read back through the
// ContextOverflowError interface.
type overflowError struct{ err error }

// Error implements error.
func (e overflowError) Error() string { return e.err.Error() }

// Unwrap keeps errors.Is and errors.As working through the wrapper.
func (e overflowError) Unwrap() error { return e.err }

// ContextOverflow reports whether the provider refused the request for its size.
func (e overflowError) ContextOverflow() bool { return llm.IsContextOverflow(e.err) }

// send hands one item to the iterator, giving up when the run is cancelled.
//
// This select is what keeps an aborted turn from leaking the goroutine: without
// it a send into a full channel waits forever.
func (s *stream) send(it item) bool {
	select {
	case s.items <- it:
		return true
	case <-s.ctx.Done():
		return false
	}
}

// Next implements piagent.AssistantEventStream.
func (s *stream) Next() (piagent.AssistantStreamEvent, error) {
	if s.done {
		return piagent.AssistantStreamEvent{}, io.EOF
	}

	it, ok := <-s.items
	if cause := context.Cause(s.ctx); cause != nil {
		s.done = true
		return piagent.AssistantStreamEvent{}, cause
	}
	if !ok {
		s.done = true
		return piagent.AssistantStreamEvent{}, io.EOF
	}
	if it.err != nil {
		s.done = true
		return piagent.AssistantStreamEvent{}, it.err
	}
	return it.event, nil
}

// Close releases the provider call. It is safe to call more than once.
func (s *stream) Close() error {
	s.once.Do(func() {
		s.cancel()
		// Drain so the goroutine can finish its send.
		go func() {
			for range s.items {
			}
		}()
	})
	return nil
}

// blockKind is which block of the message is growing.
type blockKind int

const (
	blockNone blockKind = iota
	blockThinking
	blockText
	blockTool
)

// builder turns coddy's chunks into pi's events.
//
// pi's stream reports every block with a start, its deltas, and an end carrying
// the authoritative content. coddy reports only deltas plus the complete tool
// call, so the starts and ends are synthesized here, and the end carries what
// was accumulated.
type builder struct {
	model piagent.ModelRef
	send  func(item) bool

	partial piagent.AssistantMessage
	kind    blockKind
	index   int
	started bool
}

func newBuilder(model piagent.ModelRef, send func(item) bool) *builder {
	return &builder{model: model, send: send, partial: piagent.AssistantMessage{StopReason: piagent.StopPending}}
}

// chunk handles one streamed chunk.
func (b *builder) chunk(chunk llm.StreamChunk) {
	if chunk.ReasoningDelta != "" {
		b.ensureThinking()
		b.appendThinking(chunk.ReasoningDelta)
		b.emit(piagent.AssistantStreamEvent{Type: "thinking_delta", ContentIndex: b.index, Delta: chunk.ReasoningDelta})
	}

	if chunk.TextDelta != "" {
		b.ensureText()
		b.appendText(chunk.TextDelta)
		b.emit(piagent.AssistantStreamEvent{Type: "text_delta", ContentIndex: b.index, Delta: chunk.TextDelta})
	}

	// Named, then fragments, then the complete call: coddy accumulates the
	// arguments, so nothing is glued together here.
	if chunk.ToolCallNamed != nil {
		b.closeBlock()
		b.ensureStarted()
		b.index = len(b.partial.Content)
		started := piagent.ToolCall{
			ID:   chunk.ToolCallNamed.ID,
			Name: chunk.ToolCallNamed.Name,
		}
		b.partial.Content = append(b.partial.Content, started)
		b.kind = blockTool
		b.emit(piagent.AssistantStreamEvent{
			Type:         "toolcall_start",
			ContentIndex: b.index,
			ToolCall:     &started,
		})
	}

	if chunk.ToolCallDelta != nil {
		if b.kind != blockTool {
			b.closeBlock()
			b.ensureStarted()
			b.index = len(b.partial.Content)
			b.partial.Content = append(b.partial.Content, piagent.ToolCall{})
			b.kind = blockTool
			b.emit(piagent.AssistantStreamEvent{Type: "toolcall_start", ContentIndex: b.index})
		}
		var active *piagent.ToolCall
		if tc, ok := b.partial.Content[b.index].(piagent.ToolCall); ok {
			copyTC := tc
			active = &copyTC
		}
		b.emit(piagent.AssistantStreamEvent{
			Type:         "toolcall_delta",
			ContentIndex: b.index,
			ToolCall:     active,
			Delta:        chunk.ToolCallDelta.InputJSON,
		})
	}

	if chunk.ToolCall != nil {
		if b.kind != blockTool {
			b.closeBlock()
			b.ensureStarted()
			b.index = len(b.partial.Content)
			b.partial.Content = append(b.partial.Content, piagent.ToolCall{})
			b.kind = blockTool
			b.emit(piagent.AssistantStreamEvent{Type: "toolcall_start", ContentIndex: b.index})
		}
		args := sanitizeToolCallArgs(chunk.ToolCall.InputJSON)
		call := piagent.ToolCall{
			ID:        chunk.ToolCall.ID,
			Name:      chunk.ToolCall.Name,
			Arguments: args,
		}
		b.partial.Content[b.index] = call
		b.emit(piagent.AssistantStreamEvent{
			Type:         "toolcall_end",
			ContentIndex: b.index,
			ToolCall:     &call,
			Content:      string(args),
		})
		b.kind = blockNone
		b.index = len(b.partial.Content)
	}
}

// finish closes the open block and reports the finished response.
func (b *builder) finish(response *llm.Response) {
	b.closeBlock()
	b.ensureStarted()

	final := b.message(response)
	b.emit(piagent.AssistantStreamEvent{Type: "done", Message: &final})
}

// message builds the authoritative response from what the provider returned.
//
// The blocks come from the response rather than from the deltas: deltas can be
// dropped by a transport, the response cannot.
func (b *builder) message(response *llm.Response) piagent.AssistantMessage {
	message := piagent.AssistantMessage{
		StopReason: toStopReason(response.StopReason),
		Usage:      toUsage(response),
		// The client renders which model answered, so the response names it.
		Model:    b.model.ID,
		Provider: b.model.Provider,
		API:      b.model.API,
	}

	if response.Reasoning != "" || response.ReasoningSignature != "" {
		message.Content = append(message.Content, piagent.ThinkingContent{
			Thinking:          response.Reasoning,
			ThinkingSignature: response.ReasoningSignature,
		})
	}
	if response.Content != "" {
		message.Content = append(message.Content, piagent.TextContent{Text: response.Content})
	}
	for _, call := range response.ToolCalls {
		message.Content = append(message.Content, piagent.ToolCall{
			ID:        call.ID,
			Name:      call.Name,
			Arguments: sanitizeToolCallArgs(call.InputJSON),
		})
	}

	return message
}

// ensureStarted emits the message start pi expects before any block.
func (b *builder) ensureStarted() {
	if b.started {
		return
	}
	b.started = true
	partial := b.partial
	b.emit(piagent.AssistantStreamEvent{Type: "start", Partial: &partial})
}

// ensureThinking opens a thinking block if one is not already growing.
func (b *builder) ensureThinking() {
	if b.kind == blockThinking {
		return
	}
	b.closeBlock()
	b.ensureStarted()
	b.index = len(b.partial.Content)
	b.partial.Content = append(b.partial.Content, piagent.ThinkingContent{})
	b.kind = blockThinking
	b.emit(piagent.AssistantStreamEvent{Type: "thinking_start", ContentIndex: b.index})
}

// ensureText opens a text block if one is not already growing.
func (b *builder) ensureText() {
	if b.kind == blockText {
		return
	}
	b.closeBlock()
	b.ensureStarted()
	b.index = len(b.partial.Content)
	b.partial.Content = append(b.partial.Content, piagent.TextContent{})
	b.kind = blockText
	b.emit(piagent.AssistantStreamEvent{Type: "text_start", ContentIndex: b.index})
}

func (b *builder) appendThinking(delta string) {
	block := b.partial.Content[b.index].(piagent.ThinkingContent)
	block.Thinking += delta
	b.partial.Content[b.index] = block
}

func (b *builder) appendText(delta string) {
	block := b.partial.Content[b.index].(piagent.TextContent)
	block.Text += delta
	b.partial.Content[b.index] = block
}

// closeBlock ends the block that was growing, with the content it accumulated.
func (b *builder) closeBlock() {
	switch b.kind {
	case blockThinking:
		block := b.partial.Content[b.index].(piagent.ThinkingContent)
		b.emit(piagent.AssistantStreamEvent{Type: "thinking_end", ContentIndex: b.index, Content: block.Thinking})
	case blockText:
		block := b.partial.Content[b.index].(piagent.TextContent)
		b.emit(piagent.AssistantStreamEvent{Type: "text_end", ContentIndex: b.index, Content: block.Text})
	case blockTool:
		// The complete call already arrived as toolcall_end.
	default:
		// A block kind the provider cannot emit.
	}

	if b.kind != blockNone {
		b.kind = blockNone
		b.index = len(b.partial.Content)
	}
}

func (b *builder) emit(event piagent.AssistantStreamEvent) {
	if b.send == nil {
		return
	}
	b.send(item{event: event})
}

// toStopReason maps coddy's stop reasons onto pi's.
func toStopReason(reason string) piagent.StopReason {
	switch reason {
	case "end_turn", "":
		return piagent.StopStop
	case "tool_use":
		return piagent.StopToolUse
	case "max_tokens":
		return piagent.StopLength
	default:
		return piagent.StopReason(reason)
	}
}

// toUsage maps coddy's token counters onto pi's.
//
// CacheWrite has no counterpart: coddy reports cache reads but not writes.
func toUsage(response *llm.Response) piagent.Usage {
	usage := piagent.Usage{
		Input:     response.InputTokens,
		Output:    response.OutputTokens,
		CacheRead: response.CachedInputTokens,
	}
	if response.ReasoningTokens > 0 {
		reasoning := response.ReasoningTokens
		usage.Reasoning = &reasoning
	}
	return usage
}
