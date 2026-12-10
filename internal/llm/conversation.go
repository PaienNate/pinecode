package llm

import "context"

// Conversation describes the session a provider call belongs to. The agent
// loop puts it on the context of its own Stream call only (WithConversation);
// helpers that call a provider under the turn's context - compaction, titles,
// the goal judge - do not inherit it. Providers that keep state per
// conversation (the acp provider binds a Coddy session to one ACP session)
// read it; the others ignore it.
type Conversation struct {
	// SessionID is the Coddy session id.
	SessionID string
	// CWD is the session's workspace.
	CWD string
	// Mode is the session mode: agent, plan or ask.
	Mode string
	// ACPMode is an optional explicit ACP mode ID chosen by the user for this
	// session (e.g. from the composer's ACP mode picker). Ignored gracefully
	// when the active ACP agent does not offer that mode.
	ACPMode string
	// ACPConfig carries optional explicit ACP session configOption overrides
	// (configId -> string or bool) selected by the user for this session.
	ACPConfig map[string]any
	// PermissionMode is the session's permission mode (config.PermMode*).
	PermissionMode string
	// Restricted marks a turn the surface restricted to some of Coddy's
	// tools (a messenger sender who is not an admin): a provider whose
	// agent runs tools of its own refuses it, since the restriction does
	// not reach those.
	Restricted bool
	// AskPermission asks the person who holds the session, through whatever
	// surface answers the session's own permission prompts. Nil when nobody
	// can be asked.
	AskPermission func(ctx context.Context, req PermissionRequest) (PermissionAnswer, error)
	// AskElicitation asks the person for structured input (form or URL) when an
	// ACP agent sends an elicitation/create request mid-turn. Nil when nobody
	// can be asked.
	AskElicitation func(ctx context.Context, req ElicitationRequest) (ElicitationAnswer, error)
	// ResumeSessionID is a previously bound ACP session ID persisted on the
	// conversation so a cold-started process can resume it via session/resume
	// or session/load instead of replaying a truncated text transcript.
	ResumeSessionID string
	// ResumeAfterDigest is the digest of the last message already known to the
	// persisted ACP session (from acpMessageDigest). When ResumeSessionID is
	// resumed and this digest matches in history, only messages after it are
	// sent.
	ResumeAfterDigest string
	// ResumeExternal marks a ResumeSessionID that was attached from an external
	// ACP session (via session/list) with no local PineCode transcript yet, so
	// the first turn resumes it directly and sends only the new user prompt.
	ResumeExternal bool
	// ForkFromSessionID, when non-empty and the agent advertises
	// sessionCapabilities.fork, requests a native session/fork from that ACP
	// session before continuing so child/branched sessions inherit native memory.
	ForkFromSessionID string
	// ForkAfterDigest is the digest of the last message present in
	// ForkFromSessionID so only messages after the fork point are sent.
	ForkAfterDigest string
	// OnSessionBound is notified when an ACP session is opened, resumed, or
	// forked and after a turn completes with the latest known message digest so
	// the caller can persist the binding across server restarts.
	OnSessionBound func(acpSessionID string, lastDigest string)
	// OnModeChanged is notified when an ACP agent updates its current mode ID.
	OnModeChanged func(modeID string)
	// OnTitle is notified when an ACP agent reports a session title via
	// session_info_update.
	OnTitle func(title string)
	// OnContextUsage is notified when an ACP agent reports live context window
	// usage via usage_update.
	OnContextUsage func(used int, size int)
	// OnNotice is notified when an ACP agent sends a notice or compaction status
	// update (ACP v2 session/update notice / compaction_update).
	OnNotice func(notice ACPNotice)
	// OnSubagent is notified when an ACP agent reports child subagent lifecycle
	// or delegation updates (standard v2 subagent_update / session_message or
	// flavor-extracted subagent tool calls).
	OnSubagent func(ev ACPSubagentUpdate)
	// OnStateChange is notified when an ACP v2 agent sends a state_update
	// transition ("running", "idle", "requires_action").
	OnStateChange func(ev ACPStateUpdate)
	// SteerWake is signalled when a mid-turn steering prompt arrives in the
	// session inbox while an ACP turn is in flight.
	SteerWake <-chan struct{}
	// ClaimSteer atomically claims pending steer messages from the session inbox
	// so an ACP agent supporting native prompt steering (steersWithPrompt) can
	// deliver them mid-turn without cancelling running subagents/commands.
	ClaimSteer func() ([]Message, error)
	// OnDetachedEvent, when non-nil, receives post-settle notifications or
	// interactive requests emitted by an ACP session after session/prompt has
	// returned (e.g. finished background commands or scheduled wakes).
	OnDetachedEvent func(ev ACPDetachedEvent)
	// MCPServers are MCP servers (stdio, http, sse, or acp) configured for this
	// workspace that may be forwarded on session/new according to the agent's
	// advertised mcpCapabilities.
	MCPServers []ACPMCPServer
	// MCPBridge, when non-nil and the agent advertises mcpCapabilities.acp,
	// serves MCP-over-ACP client requests (mcp/connect, mcp/message, mcp/disconnect).
	MCPBridge ACPMCPBridge
	// AdditionalDirectories are extra workspace paths forwarded when the ACP
	// agent advertises sessionCapabilities.additionalDirectories.
	AdditionalDirectories []string
	// SystemPromptAppend is optional extra system guidance forwarded only to
	// ACP extensions that explicitly advertise systemPrompt.append support.
	SystemPromptAppend string
}

// ACPMCPServer describes an MCP server passed to an ACP agent on session
// creation (stdio, http, sse, or MCP-over-ACP).
type ACPMCPServer struct {
	Name      string
	Transport string            // "http" (default when URL set), "sse", "stdio", or "acp"
	URL       string            // for http / sse
	Headers   map[string]string // for http / sse
	Command   string            // absolute executable path for stdio
	Args      []string          // arguments for stdio
	Env       map[string]string // environment variables for stdio
	ServerID  string            // for acp (MCP-over-ACP)
}

// ACPMCPBridge serves ACP v2 MCP-over-ACP requests (mcp/connect, mcp/message,
// mcp/disconnect) from the agent to PineCode's workspace MCP pool.
type ACPMCPBridge interface {
	ServerID() string
	ServerName() string
	Connect(ctx context.Context, serverID string) (string, error)
	Message(ctx context.Context, connectionID, method string, params []byte) (any, error)
	Notify(ctx context.Context, connectionID, method string, params []byte) error
	Disconnect(ctx context.Context, connectionID string) error
	Close()
}

// ElicitationRequest is a structured user input request (ACP elicitation/create)
// forwarded to the surface.
type ElicitationRequest struct {
	SessionID       string
	ToolCallID      string
	Mode            string // "form" or "url"
	Message         string
	RequestedSchema []byte // raw JSON Schema object for mode=="form"
	URL             string // target URL for mode=="url"
	ElicitationID   string // opaque id for mode=="url"
}

// ElicitationAnswer is the person's response to an ElicitationRequest.
type ElicitationAnswer struct {
	// Action is "accept", "decline", or "cancel".
	Action  string
	Content map[string]any
}

// PermissionRequest is a permission prompt a provider forwards to the person:
// the acp provider's agent asking before it runs one of its own tools.
type PermissionRequest struct {
	// ToolCallID identifies the agent's tool call.
	ToolCallID string
	Title      string
	// Kind is the ACP tool kind (read, edit, execute, ...).
	Kind string
	// Body is what the prompt shows: the tool call's content as text.
	Body    string
	Options []PermissionOption
}

// ACPNotice represents a structured status notice or compaction update emitted
// by an ACP agent (ACP v2 session/update).
type ACPNotice struct {
	Severity    string // "info", "warning", "error"
	Title       string
	Description string
	Kind        string // "notice" or "compaction"
}

// ACPSubagentUpdate represents a child subagent lifecycle or delegation event
// reported by an ACP agent (standard v2 subagent_update / session_message or
// flavor-extracted subagent tool call).
type ACPSubagentUpdate struct {
	ChildSessionID  string `json:"childSessionID"`
	ParentSessionID string `json:"parentSessionID,omitempty"`
	ToolCallID      string `json:"toolCallID,omitempty"`
	Title           string `json:"title,omitempty"`
	Prompt          string `json:"prompt,omitempty"`
	Model           string `json:"model,omitempty"`
	Status          string `json:"status,omitempty"` // "running", "completed", "failed", "cancelled"
	Result          string `json:"result,omitempty"`
}

// ACPStateUpdate represents an ACP v2 session state_update notification.
type ACPStateUpdate struct {
	State      string `json:"state"` // "running", "idle", "requires_action"
	StopReason string `json:"stopReason,omitempty"`
}

// ACPDetachedEvent represents a session event arriving on an ACP session while
// no prompt RPC is actively in flight (e.g. post-settle continuation from a
// background command, timer, or async subagent).
type ACPDetachedEvent struct {
	SessionID   string
	Text        string
	Reasoning   string
	Notice      *ACPNotice
	Subagent    *ACPSubagentUpdate
	StateChange *ACPStateUpdate
	AgentTool   *AgentToolCall
	UsageUsed   int
	UsageSize   int
	Title       string
	ModeChanged string
}

// PermissionOption is one answer the prompt offers, as the agent named it.
type PermissionOption struct {
	ID   string
	Name string
	// Kind is allow_once, allow_always, reject_once or reject_always.
	Kind string
	// Warning carries an optional security warning from extension metadata
	// (e.g. agy.security.warning on Allow Always options).
	Warning string
}

// PermissionAnswer is the person's answer: the option chosen, or none when
// the prompt was dismissed or nobody answered.
type PermissionAnswer struct {
	OptionID  string
	Cancelled bool
}

type conversationKey struct{}

// WithConversation returns ctx carrying conv.
func WithConversation(ctx context.Context, conv Conversation) context.Context {
	return context.WithValue(ctx, conversationKey{}, &conv)
}

// ConversationFrom returns the conversation ctx carries, or nil.
func ConversationFrom(ctx context.Context) *Conversation {
	conv, _ := ctx.Value(conversationKey{}).(*Conversation)
	return conv
}
