package llm

// The client side of the Agent Client Protocol as the acp provider reads it.
// The protocol itself - JSON-RPC over the agent's stdio, the requests Coddy
// sends, the initialize and prompt results - is github.com/coder/acp-go-sdk's.
// What is declared here is what Coddy decodes on its own, leniently, because
// the agents it runs send more than the SDK's schema holds:
//
//   - a session's state (session/new, set_config_option): an option of a
//     type the schema does not know would fail the whole response there, and
//     the models of an agent that still offers them the older way
//     (models, session/set_model) are not in it;
//   - session/update: Coddy as the agent streams its reasoning as a message
//     chunk of type "reasoning", and a tool call's content and raw input are
//     only shown, never interpreted;
//   - session/request_permission, for the same tool call fields.

import (
	"encoding/json"
	"strings"

	acpsdk "github.com/coder/acp-go-sdk"
)

// acpAuthRequired is the code an agent answers session/new with until the
// client called authenticate.
const acpAuthRequired = -32000

// acpMessage is the answer to a request of Coddy's: its result or its error.
type acpMessage struct {
	Result json.RawMessage
	Error  *acpRPCError
}

// acpRPCError is a JSON-RPC error object.
type acpRPCError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

// acpSessionState is what session/new returns and the agent's later
// notifications keep current: the modes, the models and the config options.
type acpSessionState struct {
	SessionID     string            `json:"sessionId"`
	Modes         *acpModeState     `json:"modes,omitempty"`
	Models        *acpModelState    `json:"models,omitempty"`
	ConfigOptions []acpConfigOption `json:"configOptions,omitempty"`
}

type acpModeState struct {
	CurrentModeID  string    `json:"currentModeId"`
	AvailableModes []acpMode `json:"availableModes"`
}

type acpMode struct {
	ID          string `json:"id"`
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
}

type acpModelState struct {
	CurrentModelID  string     `json:"currentModelId"`
	AvailableModels []acpModel `json:"availableModels"`
}

type acpModel struct {
	ModelID string `json:"modelId"`
	Name    string `json:"name,omitempty"`
}

// acpConfigOption is one session config option (select or boolean).
type acpConfigOption struct {
	ID           string          `json:"id"`
	Name         string          `json:"name,omitempty"`
	Description  string          `json:"description,omitempty"`
	Category     string          `json:"category,omitempty"`
	Type         string          `json:"type,omitempty"`
	CurrentValue json.RawMessage `json:"currentValue,omitempty"`
	Options      json.RawMessage `json:"options,omitempty"`
}

// acpConfigValue is one value of a select option.
type acpConfigValue struct {
	Value       string `json:"value"`
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
}

// values returns the select values of the option, groups flattened.
func (o acpConfigOption) values() []acpConfigValue {
	if len(o.Options) == 0 {
		return nil
	}
	var raw []json.RawMessage
	if err := json.Unmarshal(o.Options, &raw); err != nil {
		return nil
	}
	var out []acpConfigValue
	for _, r := range raw {
		var group struct {
			Group   string           `json:"group"`
			GroupID string           `json:"groupId"`
			Options []acpConfigValue `json:"options"`
		}
		if err := json.Unmarshal(r, &group); err == nil && (group.Group != "" || group.GroupID != "") {
			out = append(out, group.Options...)
			continue
		}
		var v acpConfigValue
		if err := json.Unmarshal(r, &v); err == nil && v.Value != "" {
			out = append(out, v)
		}
	}
	return out
}

// current returns the option's current value when it is a string.
func (o acpConfigOption) current() string {
	var s string
	if err := json.Unmarshal(o.CurrentValue, &s); err != nil {
		return ""
	}
	return s
}

// currentBool returns the option's current boolean value when type is "boolean".
func (o acpConfigOption) currentBool() (bool, bool) {
	var b bool
	if err := json.Unmarshal(o.CurrentValue, &b); err != nil {
		return false, false
	}
	return b, true
}

type acpSetConfigOptionResult struct {
	ConfigOptions []acpConfigOption `json:"configOptions"`
}

// acpSetModelParams is session/set_model, the older way of selecting a
// session's model, which the SDK's schema no longer has.
type acpSetModelParams struct {
	SessionID string `json:"sessionId"`
	ModelID   string `json:"modelId"`
}

// acpContentBlock is a block of a prompt as the provider builds it: text,
// an image, or an embedded text resource. acpSDKBlocks turns it into the
// protocol's ContentBlock.
type acpContentBlock struct {
	Type     string
	Text     string
	MIMEType string
	Data     string
	URI      string
}

// acpSDKBlocks is the prompt as the protocol carries it.
func acpSDKBlocks(blocks []acpContentBlock) []acpsdk.ContentBlock {
	out := make([]acpsdk.ContentBlock, 0, len(blocks))
	for _, b := range blocks {
		switch b.Type {
		case "image":
			out = append(out, acpsdk.ImageBlock(b.Data, b.MIMEType))
		case "resource":
			res := &acpsdk.TextResourceContents{
				Uri:  b.URI,
				Text: b.Text,
			}
			if b.MIMEType != "" {
				res.MimeType = acpsdk.Ptr(b.MIMEType)
			}
			out = append(out, acpsdk.ResourceBlock(acpsdk.EmbeddedResourceResource{TextResourceContents: res}))
		default:
			out = append(out, acpsdk.TextBlock(b.Text))
		}
	}
	return out
}

type acpSessionNotification struct {
	SessionID string          `json:"sessionId"`
	Update    json.RawMessage `json:"update"`
}

// acpSessionUpdate is a session/update payload, decoded leniently across ACP
// v1 and v2 schemas so unknown update kinds never break the stream.
type acpSessionUpdate struct {
	SessionUpdate     string            `json:"sessionUpdate"`
	Content           json.RawMessage   `json:"content,omitempty"`
	ToolCallID        string            `json:"toolCallId,omitempty"`
	Name              string            `json:"name,omitempty"`
	Args              json.RawMessage   `json:"args,omitempty"`
	Title             string            `json:"title,omitempty"`
	Kind              string            `json:"kind,omitempty"`
	Status            string            `json:"status,omitempty"`
	CurrentModeID     string            `json:"currentModeId,omitempty"`
	ConfigOptions     []acpConfigOption `json:"configOptions,omitempty"`
	RawInput          json.RawMessage   `json:"rawInput,omitempty"`
	RawOutput         json.RawMessage   `json:"rawOutput,omitempty"`
	Locations         []acpToolLocation `json:"locations,omitempty"`
	Entries           []acpPlanEntry    `json:"entries,omitempty"`
	Plan              *acpPlanUpdate    `json:"plan,omitempty"`
	AvailableCommands []ACPCommand      `json:"availableCommands,omitempty"`
	Used              int               `json:"used,omitempty"`
	Size              int               `json:"size,omitempty"`
	// ACP v2 fields (notice, compaction_update, state_update, terminal_*, subagent_update, session_message)
	Severity           string                 `json:"severity,omitempty"`
	Description        string                 `json:"description,omitempty"`
	CompactionID       string                 `json:"compactionId,omitempty"`
	Summary            json.RawMessage        `json:"summary,omitempty"`
	Error              json.RawMessage        `json:"error,omitempty"`
	State              json.RawMessage        `json:"state,omitempty"`
	StopReason         string                 `json:"stopReason,omitempty"`
	Usage              *acpUpdateUsage        `json:"usage,omitempty"`
	TerminalID         string                 `json:"terminalId,omitempty"`
	Command            string                 `json:"command,omitempty"`
	CWD                string                 `json:"cwd,omitempty"`
	Output             json.RawMessage        `json:"output,omitempty"`
	ExitStatus         *acpTerminalExitStatus `json:"exitStatus,omitempty"`
	Data               string                 `json:"data,omitempty"`
	SessionID          string                 `json:"sessionId,omitempty"`
	MessageID          string                 `json:"messageId,omitempty"`
	SenderSessionID    string                 `json:"senderSessionId,omitempty"`
	RecipientSessionID string                 `json:"recipientSessionId,omitempty"`
	Meta               map[string]any         `json:"_meta,omitempty"`
}

type acpPlanUpdate struct {
	Entries []acpPlanEntry `json:"entries,omitempty"`
}

type acpUpdateUsage struct {
	InputTokens  int `json:"inputTokens,omitempty"`
	OutputTokens int `json:"outputTokens,omitempty"`
	TotalTokens  int `json:"totalTokens,omitempty"`
}

func (u acpSessionUpdate) planEntries() []acpPlanEntry {
	if len(u.Entries) > 0 {
		return u.Entries
	}
	if u.Plan != nil && len(u.Plan.Entries) > 0 {
		return u.Plan.Entries
	}
	return nil
}

func (u acpSessionUpdate) stateString() string {
	trimmed := trimLeadingSpace(u.State)
	if len(trimmed) == 0 || trimmed[0] != '"' {
		return ""
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err != nil {
		return ""
	}
	return strings.TrimSpace(s)
}

type acpSubagentStateObj struct {
	State      string          `json:"state,omitempty"`
	StopReason string          `json:"stopReason,omitempty"`
	Error      json.RawMessage `json:"error,omitempty"`
}

func (u acpSessionUpdate) subagentState() (*acpSubagentStateObj, bool) {
	trimmed := trimLeadingSpace(u.State)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, false
	}
	var obj acpSubagentStateObj
	if err := json.Unmarshal(trimmed, &obj); err != nil {
		return nil, false
	}
	return &obj, true
}

// ACPCommand is one slash command advertised by an ACP agent via
// available_commands_update.
type ACPCommand struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Input       *struct {
		Hint string `json:"hint,omitempty"`
	} `json:"input,omitempty"`
}

// acpElicitationRequest is the agent's elicitation/create request (form or URL).
type acpElicitationRequest struct {
	SessionID       string          `json:"sessionId,omitempty"`
	ToolCallID      string          `json:"toolCallId,omitempty"`
	Mode            string          `json:"mode"`
	Message         string          `json:"message,omitempty"`
	RequestedSchema json.RawMessage `json:"requestedSchema,omitempty"`
	URL             string          `json:"url,omitempty"`
	ElicitationID   string          `json:"elicitationId,omitempty"`
}

// acpElicitationOutcome is the client's response to elicitation/create.
type acpElicitationOutcome struct {
	Action  string         `json:"action"` // "accept", "decline", "cancel"
	Content map[string]any `json:"content,omitempty"`
}

// acpPlanEntry is one step of an ACP "plan" session update.
type acpPlanEntry struct {
	Content  string `json:"content"`
	Priority string `json:"priority,omitempty"`
	Status   string `json:"status,omitempty"`
}

// acpToolLocation is a file a tool call works on.
type acpToolLocation struct {
	Path string `json:"path"`
}

// toolContent returns the content of a tool_call, tool_call_update (JSON array)
// or tool_call_content_chunk (single JSON object).
func (u acpSessionUpdate) toolContent() []json.RawMessage {
	trimmed := trimLeadingSpace(u.Content)
	if len(trimmed) == 0 {
		return nil
	}
	if trimmed[0] == '[' {
		var items []json.RawMessage
		if err := json.Unmarshal(trimmed, &items); err != nil {
			return nil
		}
		return items
	}
	if trimmed[0] == '{' {
		return []json.RawMessage{trimmed}
	}
	return nil
}

func trimLeadingSpace(b []byte) []byte {
	for len(b) > 0 && (b[0] == ' ' || b[0] == '\t' || b[0] == '\n' || b[0] == '\r') {
		b = b[1:]
	}
	return b
}

// acpPermissionRequest is the agent's session/request_permission.
type acpPermissionRequest struct {
	SessionID   string                `json:"sessionId"`
	Title       string                `json:"title,omitempty"`
	Description string                `json:"description,omitempty"`
	ToolCall    acpPermissionToolCall `json:"toolCall"`
	Options     []acpPermissionOption `json:"options"`
	Meta        map[string]any        `json:"_meta,omitempty"`
}

type acpPermissionToolCall struct {
	ToolCallID string            `json:"toolCallId"`
	Title      string            `json:"title,omitempty"`
	Kind       string            `json:"kind,omitempty"`
	Content    []json.RawMessage `json:"content,omitempty"`
	RawInput   json.RawMessage   `json:"rawInput,omitempty"`
	Locations  []acpToolLocation `json:"locations,omitempty"`
}

type acpPermissionOption struct {
	OptionID string         `json:"optionId"`
	Name     string         `json:"name"`
	Kind     string         `json:"kind"`
	Meta     map[string]any `json:"_meta,omitempty"`
}

// acpPermissionOutcome is Coddy's answer to a permission request: selected
// with the agent's option id, or cancelled.
type acpPermissionOutcome struct {
	Outcome  string
	OptionID string
}

// Client-capability JSON-RPC wire payloads (fs/* and terminal/*).

type acpReadTextFileRequest struct {
	SessionID string `json:"sessionId"`
	Path      string `json:"path"`
	Line      *int   `json:"line,omitempty"`
	Limit     *int   `json:"limit,omitempty"`
}

type acpReadTextFileResponse struct {
	Content string `json:"content"`
}

type acpWriteTextFileRequest struct {
	SessionID string `json:"sessionId"`
	Path      string `json:"path"`
	Content   string `json:"content"`
}

type acpWriteTextFileResponse struct{}

type acpEnvVariable struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type acpCreateTerminalRequest struct {
	SessionID       string           `json:"sessionId"`
	Command         string           `json:"command"`
	Args            []string         `json:"args,omitempty"`
	Env             []acpEnvVariable `json:"env,omitempty"`
	CWD             *string          `json:"cwd,omitempty"`
	OutputByteLimit *int             `json:"outputByteLimit,omitempty"`
}

type acpCreateTerminalResponse struct {
	TerminalID string `json:"terminalId"`
}

type acpTerminalRequest struct {
	SessionID  string `json:"sessionId"`
	TerminalID string `json:"terminalId"`
}

type acpTerminalExitStatus struct {
	ExitCode *int    `json:"exitCode,omitempty"`
	Signal   *string `json:"signal,omitempty"`
}

type acpTerminalOutputResponse struct {
	Output     string                 `json:"output"`
	Truncated  bool                   `json:"truncated"`
	ExitStatus *acpTerminalExitStatus `json:"exitStatus,omitempty"`
}

type acpEmptyResponse struct{}

// ACP v2 MCP-over-ACP wire payloads (mcp/connect, mcp/message, mcp/disconnect).

type acpMCPConnectRequest struct {
	ServerID string `json:"serverId"`
}

type acpMCPConnectResponse struct {
	ConnectionID string `json:"connectionId"`
}

type acpMCPMessageRequest struct {
	ConnectionID string          `json:"connectionId"`
	Method       string          `json:"method"`
	Params       json.RawMessage `json:"params,omitempty"`
}

type acpMCPDisconnectRequest struct {
	ConnectionID string `json:"connectionId"`
}

// ACPSessionInfo describes one external session returned by ACP session/list.
type ACPSessionInfo struct {
	SessionID             string   `json:"sessionId"`
	CWD                   string   `json:"cwd"`
	AdditionalDirectories []string `json:"additionalDirectories,omitempty"`
	Title                 string   `json:"title,omitempty"`
	UpdatedAt             string   `json:"updatedAt,omitempty"`
}

// ACPListSessionsResult is one page of sessions returned by ACP session/list.
type ACPListSessionsResult struct {
	Sessions   []ACPSessionInfo `json:"sessions"`
	NextCursor string           `json:"nextCursor,omitempty"`
}
