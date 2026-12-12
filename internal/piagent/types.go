// Package piagent is a Go port of pi's agent core (pi-agent-core 1.8.0).
//
// pi's whole agent is an LLM plus tools plus a loop. This package is that loop
// and its types, ported file for file so a difference against upstream is a
// difference someone made on purpose:
//
//	types.go   <- pi-agent-core/src/types.ts
//	loop.go    <- pi-agent-core/src/agent-loop.ts
//	agent.go   <- pi-agent-core/src/agent.ts
//	stream.go  <- pi-agent-core/src/stream-fn.ts
//
// Nothing here knows about coddy, SQLite or the HTTP layer. Providers and tools
// arrive through StreamFn and AgentTool, which internal/piagentcoddy fills with
// the code we already ported from coddy.
//
// Two ideas from pi shape everything below:
//
//   - An AgentMessage is not an LLM message. A session log also carries things
//     the model must never see (a notice, a file change, a branch marker). The
//     log holds AgentMessage; ConvertToLlm filters to []Message exactly once, at
//     the call to the model. pi calls this late conversion.
//   - The loop only knows two things: how to turn the log into a request, and
//     whether anyone wants to speak between tool calls (steering, follow-up).
//
// # Port status
//
// Against pi-agent-core 1.8.0, whose sources were recovered from the published
// packages:
//
//	ported     types.go (types.ts), loop.go (agent-loop.ts), agent.go
//	           (agent.ts), stream.go (stream-fn.ts)
//	not ported proxy.ts — it shrinks stream deltas for a browser behind a proxy.
//	           Our web UI reads message.list instead of a delta stream, so the
//	           file has no caller here. Revisit only if tokens are streamed to
//	           the browser one at a time.
//
// # Two seams left empty on purpose
//
// Both are nil, which makes this port behave exactly like upstream pi: pi
// rejects the idea of a permission check ("YOLO by default") and validates
// arguments with @earendil-works/pi-schema, a package we have not ported. The
// seams exist so either can be added without touching the loop:
//
//	AgentLoopConfig.BeforeToolCall — nil. Setting it is how a tool call gets
//	    refused; coddy's permission layer attaches here.
//	AgentLoopConfig.Validate — nil, so arguments are not schema-checked.
//	    ArgumentValidator is the seam for coddy's validator or pi-schema.
package piagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
)

// StopReason is why a model response ended.
type StopReason string

// The reasons pi distinguishes. "pending" marks a response still streaming,
// "deferred" one the provider will finish later.
const (
	StopPending  StopReason = "pending"
	StopStop     StopReason = "stop"
	StopLength   StopReason = "length"
	StopToolUse  StopReason = "toolUse"
	StopError    StopReason = "error"
	StopAborted  StopReason = "aborted"
	StopDeferred StopReason = "deferred"
)

// Usage is the token accounting of one model response.
//
// Reasoning and CacheWrite1h are subsets of other fields, not additions: Output
// already includes the reasoning tokens, and CacheWrite1h is part of CacheWrite.
type Usage struct {
	Input        int  `json:"input"`
	Output       int  `json:"output"`
	CacheRead    int  `json:"cacheRead"`
	CacheWrite   int  `json:"cacheWrite"`
	CacheWrite1h *int `json:"cacheWrite1h,omitempty"`
	Reasoning    *int `json:"reasoning,omitempty"`
}

// Content is one block of a message: text, thinking, an image or a tool call.
type Content interface {
	// ContentType is the wire discriminator, such as "text" or "toolCall".
	ContentType() string
}

// ContentList is a message body: a list of blocks.
//
// It exists because Content is an interface. encoding/json cannot pick a
// concrete type from a bare object, so the list writes the discriminator on the
// way out and dispatches on it on the way in.
type ContentList []Content

// MarshalJSON writes each block with its discriminator.
func (l ContentList) MarshalJSON() ([]byte, error) {
	if l == nil {
		return []byte("null"), nil
	}
	out := make([]json.RawMessage, 0, len(l))
	for _, block := range l {
		encoded, err := MarshalContent(block)
		if err != nil {
			return nil, err
		}
		out = append(out, encoded)
	}
	return json.Marshal(out)
}

// UnmarshalJSON reads blocks by their discriminator.
func (l *ContentList) UnmarshalJSON(data []byte) error {
	blocks, err := DecodeBlockList(data)
	if err != nil {
		return err
	}
	*l = blocks
	return nil
}

// TextContent is a run of text.
type TextContent struct {
	Text string `json:"text"`
	// TextSignature is provider metadata that has to be replayed verbatim, such
	// as an OpenAI Responses item id.
	TextSignature string `json:"textSignature,omitempty"`
}

// ContentType implements Content.
func (TextContent) ContentType() string { return "text" }

// ThinkingContent is a reasoning block. Its signature is opaque replay data the
// provider needs on the next turn.
type ThinkingContent struct {
	Thinking          string `json:"thinking"`
	ThinkingSignature string `json:"thinkingSignature,omitempty"`
	// Redacted marks thinking a safety filter replaced; the encrypted payload is
	// then only in ThinkingSignature.
	Redacted bool `json:"redacted,omitempty"`
}

// ContentType implements Content.
func (ThinkingContent) ContentType() string { return "thinking" }

// ImageContent is a base64 image.
type ImageContent struct {
	Data     string `json:"data"`
	MIMEType string `json:"mimeType"`
	Name     string `json:"name,omitempty"`
}

// ContentType implements Content.
func (ImageContent) ContentType() string { return "image" }

// ResourceContent is a text file attachment carrying its source URI and MIME
// type so ACP agents that advertise promptCapabilities.embeddedContext can
// receive it as a native embedded resource block while other providers fall
// back to plain text.
type ResourceContent struct {
	URI      string `json:"uri"`
	MIMEType string `json:"mimeType,omitempty"`
	Text     string `json:"text"`
	Name     string `json:"name,omitempty"`
}

// ContentType implements Content.
func (ResourceContent) ContentType() string { return "resource" }

// ToolCall is the model asking for a tool.
type ToolCall struct {
	ID string `json:"id"`
	// Name is the tool's name as the model sent it.
	Name string `json:"name"`
	// Arguments are the raw JSON the model produced. They are validated against
	// the tool's schema, never decoded here.
	Arguments json.RawMessage `json:"arguments"`
	// ThoughtSignature is an opaque provider signature for reusing thought
	// context.
	ThoughtSignature string `json:"thoughtSignature,omitempty"`
	// Namespace is the OpenAI Responses namespace of a dynamically loaded tool.
	Namespace string `json:"namespace,omitempty"`
	// ArgumentsError is set when the model's arguments were not a JSON object and
	// Arguments could not be trusted; the tool then fails with this message.
	ArgumentsError string `json:"argumentsError,omitempty"`
}

// ContentType implements Content.
func (ToolCall) ContentType() string { return "toolCall" }

// AgentMessage is one entry of a session log.
//
// Anything that reaches the log is an AgentMessage, including the notices and
// artifacts the model must never see. ConvertToLlm narrows the log to the
// provider's []Message at the moment of the request.
type AgentMessage interface {
	// Role is the wire discriminator: "user", "assistant", "toolResult",
	// "system", or a role an application added.
	Role() string
}

// Message is an AgentMessage the model does see.
//
// It is a separate interface so a function that builds a request cannot be
// handed a notice by mistake.
type Message interface {
	AgentMessage
	providerMessage()
}

// SystemMessage is a system-role message.
type SystemMessage struct {
	Content   string `json:"content"`
	Timestamp int64  `json:"timestamp"`
	// ToolsAdded and ToolsRemoved declare a change of the tool loadout to the
	// model. The loop computes the difference before every request, so the
	// transcript always states exactly which tools are callable.
	ToolsAdded   []string `json:"toolsAdded,omitempty"`
	ToolsRemoved []string `json:"toolsRemoved,omitempty"`
}

// Role implements AgentMessage.
func (SystemMessage) Role() string { return "system" }

// providerMessage implements Message.
func (SystemMessage) providerMessage() {}

// MarshalJSON writes the role alongside the fields, so a log entry can be read
// back without a side table.
func (m SystemMessage) MarshalJSON() ([]byte, error) {
	type wire struct {
		Role         string   `json:"role"`
		Content      string   `json:"content"`
		Timestamp    int64    `json:"timestamp"`
		ToolsAdded   []string `json:"toolsAdded,omitempty"`
		ToolsRemoved []string `json:"toolsRemoved,omitempty"`
	}
	return json.Marshal(wire{
		Role:         m.Role(),
		Content:      m.Content,
		Timestamp:    m.Timestamp,
		ToolsAdded:   m.ToolsAdded,
		ToolsRemoved: m.ToolsRemoved,
	})
}

// UserMessage is something the user said.
//
// Content is either a plain string or blocks, which is why it is an interface
// rather than a string field: an image is a block, not text.
type UserMessage struct {
	Content   UserContent `json:"content"`
	Timestamp int64       `json:"timestamp"`
	// Ephemeral marks request-only background messages (such as todo reminders or
	// mode prompts) that are appended for one model call and never persisted.
	// Providers place prompt-cache breakpoints before trailing ephemeral messages.
	Ephemeral bool `json:"ephemeral,omitempty"`
}

// Role implements AgentMessage.
func (UserMessage) Role() string { return "user" }

// providerMessage implements Message.
func (UserMessage) providerMessage() {}

// MarshalJSON writes the role and the body, whichever shape it has.
func (m UserMessage) MarshalJSON() ([]byte, error) {
	body, err := m.Content.MarshalContentJSON()
	if err != nil {
		return nil, err
	}
	type wire struct {
		Role      string          `json:"role"`
		Content   json.RawMessage `json:"content"`
		Timestamp int64           `json:"timestamp"`
	}
	return json.Marshal(wire{Role: m.Role(), Content: body, Timestamp: m.Timestamp})
}

// AssistantMessage is one model response.
type AssistantMessage struct {
	Content       ContentList `json:"content"`
	API           string      `json:"api,omitempty"`
	Provider      string      `json:"provider,omitempty"`
	Model         string      `json:"model,omitempty"`
	ResponseModel string      `json:"responseModel,omitempty"`
	ResponseID    string      `json:"responseId,omitempty"`
	Usage         Usage       `json:"usage"`
	StopReason    StopReason  `json:"stopReason"`
	ErrorMessage  string      `json:"errorMessage,omitempty"`
	RawStopReason string      `json:"rawStopReason,omitempty"`
	Timestamp     int64       `json:"timestamp"`
	DurationMs    *int64      `json:"durationMs,omitempty"`
}

// Role implements AgentMessage.
func (AssistantMessage) Role() string { return "assistant" }

// providerMessage implements Message.
func (AssistantMessage) providerMessage() {}

// Aborted reports whether the user stopped this response.
func (m AssistantMessage) Aborted() bool { return m.StopReason == StopAborted }

// MarshalJSON writes the role alongside the response.
func (m AssistantMessage) MarshalJSON() ([]byte, error) {
	type wire struct {
		Role          string      `json:"role"`
		Content       ContentList `json:"content"`
		API           string      `json:"api,omitempty"`
		Provider      string      `json:"provider,omitempty"`
		Model         string      `json:"model,omitempty"`
		ResponseModel string      `json:"responseModel,omitempty"`
		ResponseID    string      `json:"responseId,omitempty"`
		Usage         Usage       `json:"usage"`
		StopReason    StopReason  `json:"stopReason"`
		ErrorMessage  string      `json:"errorMessage,omitempty"`
		RawStopReason string      `json:"rawStopReason,omitempty"`
		Timestamp     int64       `json:"timestamp"`
		DurationMs    *int64      `json:"durationMs,omitempty"`
	}
	return json.Marshal(wire{
		Role:          m.Role(),
		Content:       m.Content,
		API:           m.API,
		Provider:      m.Provider,
		Model:         m.Model,
		ResponseModel: m.ResponseModel,
		ResponseID:    m.ResponseID,
		Usage:         m.Usage,
		StopReason:    m.StopReason,
		ErrorMessage:  m.ErrorMessage,
		RawStopReason: m.RawStopReason,
		Timestamp:     m.Timestamp,
		DurationMs:    m.DurationMs,
	})
}

// ToolResultMessage is what a tool returned for one ToolCall.
type ToolResultMessage struct {
	ToolCallID string          `json:"toolCallId"`
	ToolName   string          `json:"toolName"`
	Content    ContentList     `json:"content"`
	Details    json.RawMessage `json:"details,omitempty"`
	IsError    bool            `json:"isError"`
	Timestamp  int64           `json:"timestamp"`
	DurationMs *int64          `json:"durationMs,omitempty"`
}

// Role implements AgentMessage.
func (ToolResultMessage) Role() string { return "toolResult" }

// providerMessage implements Message.
func (ToolResultMessage) providerMessage() {}

// MarshalJSON writes the role alongside the result.
func (m ToolResultMessage) MarshalJSON() ([]byte, error) {
	type wire struct {
		Role       string          `json:"role"`
		ToolCallID string          `json:"toolCallId"`
		ToolName   string          `json:"toolName"`
		Content    ContentList     `json:"content"`
		Details    json.RawMessage `json:"details,omitempty"`
		IsError    bool            `json:"isError"`
		Timestamp  int64           `json:"timestamp"`
		DurationMs *int64          `json:"durationMs,omitempty"`
	}
	return json.Marshal(wire{
		Role:       m.Role(),
		ToolCallID: m.ToolCallID,
		ToolName:   m.ToolName,
		Content:    m.Content,
		Details:    m.Details,
		IsError:    m.IsError,
		Timestamp:  m.Timestamp,
		DurationMs: m.DurationMs,
	})
}

// CustomMessage is an AgentMessage an application defined, kept as raw JSON so
// an unknown role survives a round trip instead of being dropped.
//
// This is where pi's declaration merging lands in Go: the log accepts any role,
// and only the conversion to a request decides what the model may see.
type CustomMessage struct {
	MessageRole string
	Raw         json.RawMessage
}

// Role implements AgentMessage.
func (m CustomMessage) Role() string { return m.MessageRole }

// MarshalJSON returns the payload as it arrived.
func (m CustomMessage) MarshalJSON() ([]byte, error) {
	if len(m.Raw) == 0 {
		return json.Marshal(map[string]string{"role": m.MessageRole})
	}
	return m.Raw, nil
}

// UserContent is a user message body: either plain text or content blocks.
type UserContent interface {
	// MarshalContentJSON writes the body in its own shape.
	MarshalContentJSON() (json.RawMessage, error)
}

// UserText is a plain-text user body.
type UserText string

// MarshalContentJSON writes the body as a JSON string.
func (t UserText) MarshalContentJSON() (json.RawMessage, error) {
	return json.Marshal(string(t))
}

// UserBlocks is a block-list user body.
type UserBlocks []Content

// MarshalContentJSON writes the body as a list of typed blocks.
func (b UserBlocks) MarshalContentJSON() (json.RawMessage, error) {
	return ContentList(b).MarshalJSON()
}

// ConvertToLlm narrows the session log to what the provider accepts.
//
// It is the only place allowed to drop messages, which is what keeps notices,
// artifacts and branch markers out of the model's context.
type ConvertToLlm func(messages []AgentMessage) ([]Message, error)

// TransformContext rewrites the log before conversion: pruning, or injecting
// context the provider should see.
type TransformContext func(messages []AgentMessage) ([]AgentMessage, error)

// MessageSource hands the loop messages that arrived while it was working.
//
// Steering is read between tool calls and stops the remaining tool calls;
// follow-up is read when the agent is about to stop and restarts it.
type MessageSource func() ([]AgentMessage, error)

// ToolExecutionMode chooses how the calls of one assistant message run.
type ToolExecutionMode string

const (
	// ToolExecutionSequential prepares, runs and finalizes each call before the
	// next one starts.
	ToolExecutionSequential ToolExecutionMode = "sequential"
	// ToolExecutionParallel prepares sequentially, then runs the allowed calls
	// concurrently, reporting results in completion order.
	ToolExecutionParallel ToolExecutionMode = "parallel"
)

// ToolEffectKind classifies a tool call's side-effect profile for fine-grained
// parallel batch scheduling.
type ToolEffectKind string

const (
	// ToolEffectRead observes state without mutating the workspace.
	ToolEffectRead ToolEffectKind = "read"
	// ToolEffectWrite mutates specific filesystem path(s).
	ToolEffectWrite ToolEffectKind = "write"
	// ToolEffectExec executes arbitrary commands or interactive side effects and
	// acts as a scheduling barrier.
	ToolEffectExec ToolEffectKind = "exec"
)

// ToolEffect describes the concurrency footprint of one concrete tool call.
type ToolEffect struct {
	Kind   ToolEffectKind
	Paths  []string
	Global bool
}

// EffectDeclarer is an optional interface an AgentTool may implement to enable
// fine-grained effect + file-path scheduling within a multi-tool batch.
type EffectDeclarer interface {
	DeclareEffect(args json.RawMessage) ToolEffect
}

// QueueMode chooses how many queued messages are injected at a drain point.
type QueueMode string

const (
	// QueueAll drains every queued message at a drain point.
	QueueAll QueueMode = "all"
	// QueueOneAtATime drains only the oldest, leaving the rest for later.
	QueueOneAtATime QueueMode = "one-at-a-time"
)

// ModelRef names the model a request goes to.
//
// pi's Model carries the whole catalogue entry (cost, modalities, thinking
// maps). The loop needs an identity and the adapter that streams it, so the
// remaining fields stay in the adapter.
type ModelRef struct {
	ID       string `json:"id"`
	Provider string `json:"provider"`
	API      string `json:"api"`
	BaseURL  string `json:"baseUrl,omitempty"`
	// ContextWindow is what a compaction decision is measured against.
	ContextWindow int  `json:"contextWindow,omitempty"`
	MaxTokens     int  `json:"maxTokens,omitempty"`
	Reasoning     bool `json:"reasoning,omitempty"`
}

// StreamOptions are the per-request knobs the loop passes through untouched.
type StreamOptions struct {
	APIKey        string   `json:"apiKey,omitempty"`
	ThinkingLevel string   `json:"thinkingLevel,omitempty"`
	Temperature   *float64 `json:"temperature,omitempty"`
	MaxTokens     *int     `json:"maxTokens,omitempty"`
	// Tools is the loadout the model may call on this request. pi passes it
	// through the spread of the loop config; Go needs it named.
	Tools []AgentTool `json:"-"`
}

// AgentContext is the state a run works on: the log so far, and the tools the
// runtime can actually execute.
type AgentContext struct {
	Messages []AgentMessage
	Tools    []AgentTool
}

// AgentTurnContext is a finished turn as the turn hooks see it.
type AgentTurnContext struct {
	Message     AgentMessage
	ToolResults []AgentMessage
	Context     AgentContext
	NewMessages []AgentMessage
}

// AgentTurnDecision ends the loop, or continues it for one more turn.
type AgentTurnDecision struct {
	// End stops the agent; anything else lets the loop continue.
	End bool
}

// AgentLoopTurnUpdate is the context or model change a turn hook may ask for.
type AgentLoopTurnUpdate struct {
	Context       *AgentContext
	Messages      []AgentMessage
	Model         *ModelRef
	ThinkingLevel *string
}

// PrepareNextTurn runs after a turn and before the next one starts, which is
// where compaction lands: it may swap in a shortened context.
type PrepareNextTurn func(ctx context.Context, turn AgentTurnContext) (*AgentLoopTurnUpdate, error)

// OverflowRecovery shortens the context after a provider refused the request as
// larger than its window.
//
// The step that failed is retried with whatever context the hook returns, so a
// session that grew past the window recovers instead of ending. It runs at most
// once per run: a request refused twice for its size is not a size problem.
type OverflowRecovery func(ctx context.Context, turn AgentTurnContext) (*AgentLoopTurnUpdate, error)

// ContextOverflowError is implemented by a stream error that reports the
// request was refused for its size rather than for its content.
type ContextOverflowError interface {
	error
	// ContextOverflow reports the refusal.
	ContextOverflow() bool
}

// PrepareRequestContext is what a request hook sees just before the model call.
type PrepareRequestContext struct {
	Context       AgentContext
	Model         ModelRef
	ThinkingLevel string
}

// PrepareRequest may rewrite the request right before it goes out.
type PrepareRequest func(ctx context.Context, req PrepareRequestContext) (*AgentLoopTurnUpdate, error)

// FinishTurn runs after a turn's tool results are in, and may end the run.
type FinishTurn func(ctx context.Context, turn AgentTurnContext) (*AgentTurnDecision, error)

// AgentLoopConfig is everything the loop may consult while it runs.
//
// Notably absent: a step limit. pi's loop ends when the model stops asking for
// tools, and a cap on steps only ever cut a working turn short.
type AgentLoopConfig struct {
	Model   ModelRef
	Options StreamOptions

	// ConvertToLlm is required: it is the only way the loop reaches a provider
	// with messages the provider understands.
	ConvertToLlm ConvertToLlm
	// TransformContext is optional pruning or context injection before
	// conversion.
	TransformContext TransformContext
	// GetSteeringMessages is read between tool calls; messages it returns stop
	// the remaining calls and are appended to the context.
	GetSteeringMessages MessageSource
	// GetFollowUpMessages is read when the agent is about to stop; messages it
	// returns put the loop back to work instead of ending it.
	GetFollowUpMessages MessageSource
	// GetAPIKey resolves a key per request, which is what lets an expired OAuth
	// token be refreshed mid-session.
	GetAPIKey func(provider string) (string, error)

	// PrepareNextTurn, PrepareRequest and FinishTurn are pi's turn hooks.
	PrepareNextTurn PrepareNextTurn
	PrepareRequest  PrepareRequest
	FinishTurn      FinishTurn
	// RecoverOverflow shortens the context when a provider refuses the request
	// as larger than its window. Nil leaves the error to the caller.
	RecoverOverflow OverflowRecovery

	ToolExecution ToolExecutionMode

	// MaxSteps caps the number of LLM request iterations in one run to prevent
	// runaway token-burning loops. Zero disables the cap.
	MaxSteps int

	// Validate checks the model's arguments against a tool's schema. pi uses
	// pi-schema and coerces first; the port keeps the seam so our validator can
	// be swapped for a full JSON Schema engine without touching the loop.
	Validate ArgumentValidator

	// BeforeToolCall can refuse a call; coddy's permission layer attaches here.
	BeforeToolCall func(ctx context.Context, call BeforeToolCallContext) (BeforeToolCallResult, error)
	// AfterToolCall can rewrite a result before the model sees it.
	AfterToolCall func(ctx context.Context, call AfterToolCallContext) (AfterToolCallResult, error)
}

// AgentTool is one capability the model may call.
type AgentTool interface {
	Name() string
	Description() string
	// Parameters is the JSON schema the model's arguments are validated against.
	Parameters() json.RawMessage
	// ExecutionMode is sequential for a tool that cannot run beside another one.
	// Any other value lets the batch run in parallel.
	ExecutionMode() ToolExecutionMode
	// PrepareArguments may rewrite the model's arguments before validation.
	PrepareArguments(raw json.RawMessage) json.RawMessage
	// Execute runs the call. onUpdate may report progress; it may be nil.
	Execute(ctx context.Context, call ToolCall, args json.RawMessage, onUpdate ToolUpdateFunc) (AgentToolResult, error)
}

// ArgumentValidator validates and coerces a tool call's arguments.
type ArgumentValidator interface {
	Validate(schema json.RawMessage, args json.RawMessage) (json.RawMessage, error)
}

// ToolUpdateFunc reports partial progress of a running tool.
type ToolUpdateFunc func(partial AgentToolResult)

// AgentToolResult is what a tool returns to the model.
type AgentToolResult struct {
	Content ContentList
	// Details is extra data kept in the session log and not sent to the model.
	Details json.RawMessage
	// Usage is the tool's own accounting, not part of the model's context.
	Usage *Usage
	// Terminate asks the loop to stop after a batch where every call says so.
	Terminate bool
	IsError   bool
}

// AgentToolCallOutcome is one finished tool call.
type AgentToolCallOutcome struct {
	ToolCall   ToolCall
	Result     AgentToolResult
	IsError    bool
	DurationMs *int64
}

// BeforeToolCallContext is the state a before-tool-call hook sees.
type BeforeToolCallContext struct {
	AssistantMessage AgentMessage
	ToolCall         ToolCall
	// Args are the model's arguments after preparation and validation.
	Args    json.RawMessage
	Context AgentContext
}

// BeforeToolCallResult is the hook's answer: run the call, or block it.
type BeforeToolCallResult struct {
	Block bool
	// Reason is shown to the model when Block is set.
	Reason string
	// Terminate ends the loop after this batch.
	Terminate bool
}

// AfterToolCallContext is the state an after-tool-call hook sees.
type AfterToolCallContext struct {
	AssistantMessage AgentMessage
	ToolCall         ToolCall
	Args             json.RawMessage
	Result           AgentToolResult
	IsError          bool
	Context          AgentContext
}

// AfterToolCallResult rewrites a result. Unset fields keep the tool's value.
type AfterToolCallResult struct {
	Content   ContentList
	Details   json.RawMessage
	IsError   *bool
	Terminate *bool
}

// AgentEvent is one step of the loop's lifecycle.
//
// Three levels nest: agent start/end, turn start/end, and per message and per
// tool start/update/end. Every level reports both edges, which is what makes a
// run observable without instrumenting the loop.
type AgentEvent struct {
	Type AgentEventType `json:"type"`

	// Message is set by the message and turn events.
	Message AgentMessage `json:"message,omitempty"`
	// AssistantMessageEvent is set by message_update.
	AssistantMessageEvent *AssistantStreamEvent `json:"assistantMessageEvent,omitempty"`
	// Messages is set by agent_end.
	Messages []AgentMessage `json:"messages,omitempty"`
	// ToolResults is set by turn_end.
	ToolResults []AgentMessage `json:"toolResults,omitempty"`

	// The tool events.
	ToolCallID    string          `json:"toolCallId,omitempty"`
	ToolName      string          `json:"toolName,omitempty"`
	Args          json.RawMessage `json:"args,omitempty"`
	PartialResult json.RawMessage `json:"partialResult,omitempty"`
	Result        json.RawMessage `json:"result,omitempty"`
	IsError       bool            `json:"isError,omitempty"`
}

// AgentEventType names one lifecycle event.
type AgentEventType string

const (
	EventAgentStart          AgentEventType = "agent_start"
	EventAgentEnd            AgentEventType = "agent_end"
	EventTurnStart           AgentEventType = "turn_start"
	EventTurnEnd             AgentEventType = "turn_end"
	EventMessageStart        AgentEventType = "message_start"
	EventMessageUpdate       AgentEventType = "message_update"
	EventMessageEnd          AgentEventType = "message_end"
	EventToolExecutionStart  AgentEventType = "tool_execution_start"
	EventToolExecutionUpdate AgentEventType = "tool_execution_update"
	EventToolExecutionEnd    AgentEventType = "tool_execution_end"
)

// AgentToolDiff is a structured file diff reported by an external agent tool.
type AgentToolDiff struct {
	Path    string `json:"path"`
	OldText string `json:"old_text,omitempty"`
	NewText string `json:"new_text,omitempty"`
}

// AgentToolEvent reports progress or completion of a tool executed internally
// by an external agent provider (such as an ACP agent). Unlike ToolCall, the
// loop never executes it locally; subscribers render and persist it alongside
// the assistant message.
type AgentToolEvent struct {
	ID        string          `json:"id"`
	Name      string          `json:"name,omitempty"`
	Title     string          `json:"title,omitempty"`
	Kind      string          `json:"kind,omitempty"`
	Status    string          `json:"status,omitempty"`
	Input     string          `json:"input,omitempty"`
	Output    string          `json:"output,omitempty"`
	Locations []string        `json:"locations,omitempty"`
	Diffs     []AgentToolDiff `json:"diffs,omitempty"`
}

// AssistantStreamEvent is one delta of a streaming model response.
//
// A block is empty at its start event and grows through its deltas; the end
// event carries the authoritative content. Tool-call arguments arrive as
// partial JSON in the deltas and are only whole at the end.
type AssistantStreamEvent struct {
	Type string `json:"type"`
	// ContentIndex is the block of the message this event belongs to.
	ContentIndex int    `json:"contentIndex,omitempty"`
	Delta        string `json:"delta,omitempty"`
	Content      string `json:"content,omitempty"`
	// ToolCall is set by a toolcall_end event.
	ToolCall *ToolCall `json:"toolCall,omitempty"`
	// AgentTool is set by an agent_tool event (external agent tool activity).
	AgentTool *AgentToolEvent `json:"agentTool,omitempty"`
	// Partial is the message as it stands, for message_update.
	Partial *AssistantMessage `json:"partial,omitempty"`
	// Message is the finished response, for done and error.
	Message *AssistantMessage `json:"message,omitempty"`
	Reason  StopReason        `json:"reason,omitempty"`
}

// AssistantEventStream is a model response being produced.
//
// It is an iterator rather than a channel: the loop decides when to pull, which
// keeps a cancelled turn from leaving a goroutine blocked on a send.
type AssistantEventStream interface {
	// Next returns the next event, or io.EOF when the response is finished.
	Next() (AssistantStreamEvent, error)
	// Close releases the response; it is safe to call twice.
	Close() error
}

// StreamFn starts a model response.
//
// It is the seam the whole port hangs on: pi injects its model runtime here
// (setDefaultStreamFn), and we inject coddy's provider adapters instead.
type StreamFn func(ctx context.Context, model ModelRef, messages []Message, opts StreamOptions) (AssistantEventStream, error)

// DecodeBlockList reads a JSON array of content blocks.
func DecodeBlockList(raw json.RawMessage) ([]Content, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var entries []json.RawMessage
	if err := json.Unmarshal(raw, &entries); err != nil {
		return nil, fmt.Errorf("decode content list: %w", err)
	}
	blocks := make([]Content, 0, len(entries))
	for _, entry := range entries {
		block, err := DecodeContent(entry)
		if err != nil {
			return nil, err
		}
		blocks = append(blocks, block)
	}
	return blocks, nil
}

// DecodeContent turns one block's JSON into the matching Content.
//
// An unknown block type is an error rather than a silent drop: a provider that
// grows a new block must become visible here, not vanish from the transcript.
func DecodeContent(raw json.RawMessage) (Content, error) {
	var head struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(raw, &head); err != nil {
		return nil, fmt.Errorf("decode content: %w", err)
	}

	switch head.Type {
	case "text":
		var block TextContent
		if err := json.Unmarshal(raw, &block); err != nil {
			return nil, fmt.Errorf("decode text content: %w", err)
		}
		return block, nil
	case "thinking":
		var block ThinkingContent
		if err := json.Unmarshal(raw, &block); err != nil {
			return nil, fmt.Errorf("decode thinking content: %w", err)
		}
		return block, nil
	case "image":
		var block ImageContent
		if err := json.Unmarshal(raw, &block); err != nil {
			return nil, fmt.Errorf("decode image content: %w", err)
		}
		return block, nil
	case "resource":
		var block ResourceContent
		if err := json.Unmarshal(raw, &block); err != nil {
			return nil, fmt.Errorf("decode resource content: %w", err)
		}
		return block, nil
	case "toolCall":
		var block ToolCall
		if err := json.Unmarshal(raw, &block); err != nil {
			return nil, fmt.Errorf("decode tool call content: %w", err)
		}
		return block, nil
	default:
		return nil, fmt.Errorf("decode content: unsupported block type %q", head.Type)
	}
}

// MarshalContent renders one block with its type discriminator, which Content
// implementations do not carry as a field.
func MarshalContent(block Content) (json.RawMessage, error) {
	if block == nil {
		return nil, errors.New("marshal content: nil block")
	}

	body, err := json.Marshal(block)
	if err != nil {
		return nil, fmt.Errorf("marshal %s content: %w", block.ContentType(), err)
	}

	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err != nil {
		return nil, fmt.Errorf("marshal %s content: %w", block.ContentType(), err)
	}
	kind, err := json.Marshal(block.ContentType())
	if err != nil {
		return nil, fmt.Errorf("marshal %s content type: %w", block.ContentType(), err)
	}
	fields["type"] = kind

	return json.Marshal(fields)
}

// DecodeAgentMessage reads one log entry, keeping an unknown role as a
// CustomMessage instead of failing.
func DecodeAgentMessage(raw json.RawMessage) (AgentMessage, error) {
	var head struct {
		Role string `json:"role"`
	}
	if err := json.Unmarshal(raw, &head); err != nil {
		return nil, fmt.Errorf("decode message: %w", err)
	}

	switch head.Role {
	case "user":
		return decodeUserMessage(raw)
	case "assistant":
		var message AssistantMessage
		if err := json.Unmarshal(raw, &message); err != nil {
			return nil, fmt.Errorf("decode assistant message: %w", err)
		}
		return message, nil
	case "toolResult":
		var message ToolResultMessage
		if err := json.Unmarshal(raw, &message); err != nil {
			return nil, fmt.Errorf("decode tool result: %w", err)
		}
		return message, nil
	case "system":
		var message SystemMessage
		if err := json.Unmarshal(raw, &message); err != nil {
			return nil, fmt.Errorf("decode system message: %w", err)
		}
		return message, nil
	case "":
		return nil, errors.New("decode message: missing role")
	default:
		return CustomMessage{MessageRole: head.Role, Raw: append(json.RawMessage(nil), raw...)}, nil
	}
}

// EncodeAgentMessage writes one log entry, role included.
func EncodeAgentMessage(message AgentMessage) (json.RawMessage, error) {
	if message == nil {
		return nil, errors.New("encode message: nil message")
	}
	encoded, err := json.Marshal(message)
	if err != nil {
		return nil, fmt.Errorf("encode %s message: %w", message.Role(), err)
	}
	return encoded, nil
}

// decodeUserMessage reads a user body that may be text or blocks.
func decodeUserMessage(raw json.RawMessage) (AgentMessage, error) {
	var head struct {
		Content   json.RawMessage `json:"content"`
		Timestamp int64           `json:"timestamp"`
	}
	if err := json.Unmarshal(raw, &head); err != nil {
		return nil, fmt.Errorf("decode user message: %w", err)
	}

	message := UserMessage{Timestamp: head.Timestamp}
	if len(head.Content) > 0 && head.Content[0] == '"' {
		var text string
		if err := json.Unmarshal(head.Content, &text); err != nil {
			return nil, fmt.Errorf("decode user text: %w", err)
		}
		message.Content = UserText(text)
		return message, nil
	}

	blocks, err := DecodeBlockList(head.Content)
	if err != nil {
		return nil, err
	}
	message.Content = UserBlocks(blocks)
	return message, nil
}
