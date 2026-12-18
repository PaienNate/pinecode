// These types are the wire contract the web UI expects, and this package is the
// authority the TypeScript client is generated from: the UI is built out of what
// this package serves. Field names, optionality and shapes must match the
// frontend exactly, because it deserialises them without a schema check: a
// renamed field fails silently in the browser.

package contract

import (
	"net/http"

	"github.com/danielgtaylor/huma/v2"
)

// RegisterSession mounts the session operations. Every handler goes through the
// dispatcher, so an operation that is not implemented yet still answers with
// a valid, empty body instead of a 404 the UI cannot render.
func RegisterSession(api huma.API, h Handler) {
	registerSessionGoal(api, h)
	huma.Register(api, ExperimentalSessionWaitOp, wrap[ExperimentalSessionWaitRequest, ExperimentalSessionWaitResponse]("experimental.session.wait", h))
	huma.Register(api, SessionActiveOp, wrap[SessionActiveRequest, SessionActiveResponse]("session.active", h))
	huma.Register(api, SessionACPModeSetOp, wrap[SessionACPModeSetRequest, SessionACPModeSetResponse]("session.acpMode.set", h))
	huma.Register(api, SessionACPConfigSetOp, wrap[SessionACPConfigSetRequest, SessionACPConfigSetResponse]("session.acpConfig.set", h))
	huma.Register(api, SessionACPSubagentOpenOp, wrap[SessionACPSubagentOpenRequest, SessionACPSubagentOpenResponse]("session.acpSubagent.open", h))
	huma.Register(api, SessionBackgroundOp, wrap[SessionBackgroundRequest, SessionBackgroundResponse]("session.background", h))
	huma.Register(api, SessionCommandOp, wrap[SessionCommandRequest, SessionCommandResponse]("session.command", h))
	huma.Register(api, SessionCompactOp, wrap[SessionCompactRequest, SessionCompactResponse]("session.compact", h))
	huma.Register(api, SessionCreateOp, wrap[SessionCreateRequest, SessionCreateResponse]("session.create", h))
	huma.Register(api, SessionDiffOp, wrap[SessionDiffRequest, SessionDiffResponse]("session.diff", h))
	registerSessionTree(api, h)
	huma.Register(api, SessionFormCancelOp, wrap[SessionFormCancelRequest, SessionFormCancelResponse]("session.form.cancel", h))
	huma.Register(api, SessionFormListOp, wrap[SessionFormListRequest, SessionFormListResponse]("session.form.list", h))
	huma.Register(api, SessionFormReplyOp, wrap[SessionFormReplyRequest, SessionFormReplyResponse]("session.form.reply", h))
	huma.Register(api, SessionGenerateOp, wrap[SessionGenerateRequest, SessionGenerateResponse2]("session.generate", h))
	huma.Register(api, SessionGetOp, wrap[SessionGetRequest, SessionGetResponse]("session.get", h))
	huma.Register(api, SessionInboxCancelOp, wrap[SessionInboxCancelRequest, SessionInboxCancelResponse]("session.inbox.cancel", h))
	huma.Register(api, SessionInboxListOp, wrap[SessionInboxListRequest, SessionInboxListResponse]("session.inbox.list", h))
	huma.Register(api, SessionInboxUpdateOp, wrap[SessionInboxUpdateRequest, SessionInboxUpdateResponse]("session.inbox.update", h))
	huma.Register(api, SessionInterruptOp, wrap[SessionInterruptRequest, SessionInterruptResponse2]("session.interrupt", h))
	huma.Register(api, SessionListOp, wrap[SessionListRequest, SessionListResponse]("session.list", h))
	huma.Register(api, SessionMessageGetOp, wrap[SessionMessageGetRequest, SessionMessageGetResponse]("session.message.get", h))
	huma.Register(api, SessionMessageListOp, wrap[SessionMessageListRequest, SessionMessageListResponse]("session.message.list", h))
	huma.Register(api, SessionMoveOp, wrap[SessionMoveRequest, SessionMoveResponse]("session.move", h))
	huma.Register(api, SessionPromptOp, wrap[SessionPromptRequest, SessionPromptResponse]("session.prompt", h))
	huma.Register(api, SessionRemoveOp, wrap[SessionRemoveRequest, SessionRemoveResponse]("session.remove", h))
	huma.Register(api, SessionRevertClearOp, wrap[SessionRevertClearRequest, SessionRevertClearResponse]("session.revert.clear", h))
	huma.Register(api, SessionRevertCommitOp, wrap[SessionRevertCommitRequest, SessionRevertCommitResponse]("session.revert.commit", h))
	huma.Register(api, SessionRevertStageOp, wrap[SessionRevertStageRequest, SessionRevertStageResponse]("session.revert.stage", h))
	huma.Register(api, SessionShellOp, wrap[SessionShellRequest, SessionShellResponse]("session.shell", h))
	huma.Register(api, SessionSwitchAgentOp, wrap[SessionSwitchAgentRequest, SessionSwitchAgentResponse]("session.switchAgent", h))
	huma.Register(api, SessionSwitchModelOp, wrap[SessionSwitchModelRequest, SessionSwitchModelResponse]("session.switchModel", h))
	huma.Register(api, SessionUpdateOp, wrap[SessionUpdateRequest, SessionUpdateResponse]("session.update", h))
	huma.Register(api, SessionViewOp, wrap[SessionViewRequest, SessionViewResponse]("session.view", h))
}

// ExperimentalSessionWaitRequest is the request for POST /api/experimental/session/{sessionID}/wait.
type ExperimentalSessionWaitRequest struct {
	SessionID SessionID `path:"sessionID" required:"true"`
}

// ExperimentalSessionWaitResponse is the empty experimental.session.wait response.
type ExperimentalSessionWaitResponse struct{}

var ExperimentalSessionWaitOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/experimental/session/{sessionID}/wait",
	OperationID: "experimental.session.wait",
	Summary:     "Wait for session",
	Tags:        []string{"session"},
}

// SessionActiveRequest is the request for GET /api/session/active.
type SessionActiveRequest struct {
	_ struct{} `json:"-"`
}

// SessionActiveResponse is the 200 response for session.active.
type SessionActiveResponse struct {
	Body SessionActiveResponseBody
}

var SessionActiveOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/session/active",
	OperationID: "session.active",
	Summary:     "List active sessions",
	Tags:        []string{"session"},
}

// SessionBackgroundRequest is the request for POST /api/session/{sessionID}/background.
type SessionBackgroundRequest struct {
	SessionID SessionID `path:"sessionID" required:"true"`
}

// SessionBackgroundResponse is the empty session.background response.
type SessionBackgroundResponse struct{}

var SessionBackgroundOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/session/{sessionID}/background",
	OperationID: "session.background",
	Summary:     "Background blocking session tools",
	Tags:        []string{"session"},
}

// SessionACPModeSetRequestBody sets or clears the explicit ACP mode ID for a session.
type SessionACPModeSetRequestBody struct {
	Mode string `json:"mode"`
}

// SessionACPModeSetRequest is the request for POST /api/session/{sessionID}/acp-mode.
type SessionACPModeSetRequest struct {
	SessionID SessionID `path:"sessionID" required:"true"`
	Body      SessionACPModeSetRequestBody
}

// SessionACPModeSetResponse confirms the stored ACP mode ID.
type SessionACPModeSetResponse struct {
	Body struct {
		Mode string `json:"mode"`
	}
}

var SessionACPModeSetOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/session/{sessionID}/acp-mode",
	OperationID: "session.acpMode.set",
	Summary:     "Set session ACP mode",
	Tags:        []string{"session"},
}

// SessionACPConfigSetRequestBody sets or clears one dynamic ACP configOption on a session.
type SessionACPConfigSetRequestBody struct {
	ConfigID  string  `json:"configID" required:"true"`
	Value     *string `json:"value,omitempty"`
	BoolValue *bool   `json:"boolValue,omitempty"`
}

// SessionACPConfigSetRequest is the request for POST /api/session/{sessionID}/acp-config.
type SessionACPConfigSetRequest struct {
	SessionID SessionID `path:"sessionID" required:"true"`
	Body      SessionACPConfigSetRequestBody
}

// SessionACPConfigSetResponse confirms the updated ACP config map and whether
// it was applied live to an active ACP session.
type SessionACPConfigSetResponse struct {
	Body struct {
		ConfigID string         `json:"configID"`
		Applied  bool           `json:"applied"`
		Config   map[string]any `json:"config"`
	}
}

var SessionACPConfigSetOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/session/{sessionID}/acp-config",
	OperationID: "session.acpConfig.set",
	Summary:     "Set session ACP dynamic config option",
	Tags:        []string{"session"},
}

// SessionACPSubagentOpenRequestBody identifies an external ACP (e.g. agy) subagent
// transcript to open as a read-only PineCode child session.
type SessionACPSubagentOpenRequestBody struct {
	ACPConversationID string `json:"acpConversationID" required:"true"`
	LogPath           string `json:"logPath,omitempty"`
	ToolCallID        string `json:"toolCallID,omitempty"`
	Role              string `json:"role,omitempty"`
	Title             string `json:"title,omitempty"`
	Prompt            string `json:"prompt,omitempty"`
}

// SessionACPSubagentOpenRequest is the request for POST /api/session/{sessionID}/acp-subagent/open.
type SessionACPSubagentOpenRequest struct {
	SessionID SessionID `path:"sessionID" required:"true"`
	Body      SessionACPSubagentOpenRequestBody
}

// SessionACPSubagentOpenResponse returns the linked child session for the ACP subagent.
type SessionACPSubagentOpenResponse struct {
	Body struct {
		Data    SessionInfo `json:"data"`
		Created bool        `json:"created"`
	}
}

var SessionACPSubagentOpenOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/session/{sessionID}/acp-subagent/open",
	OperationID: "session.acpSubagent.open",
	Summary:     "Open an external ACP subagent transcript as a child session",
	Tags:        []string{"session"},
}

// SessionCommandRequestBody is the request body of session.command.
type SessionCommandRequestBody struct {
	Agents []PromptAgentAttachment `json:"agents,omitempty"`
	// AttachmentReferences are model-visible notes appended after template expansion.
	AttachmentReferences []string                     `json:"attachmentReferences,omitempty"`
	Delivery             *SessionInboxDelivery        `json:"delivery,omitempty"`
	Files                []PromptInputFileAttachment  `json:"files,omitempty"`
	Name                 string                       `json:"name"`
	Skills               []PromptInputSkillAttachment `json:"skills,omitempty"`
	Text                 string                       `json:"text"`
}

// SessionCommandRequest is the request for POST /api/session/{sessionID}/command.
type SessionCommandRequest struct {
	SessionID SessionID `path:"sessionID" required:"true"`
	Body      SessionCommandRequestBody
}

// SessionCommandResponse is the empty session.command response.
type SessionCommandResponse struct{}

var SessionCommandOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/session/{sessionID}/command",
	OperationID: "session.command",
	Summary:     "Run command",
	Tags:        []string{"session"},
}

// SessionCompactRequestBody is the request body of session.compact.
type SessionCompactRequestBody struct {
	Delivery *SessionInboxDelivery `json:"delivery,omitempty"`
	ID       *SessionMessageID     `json:"id,omitempty"`
}

// SessionCompactRequest is the request for POST /api/session/{sessionID}/compact.
type SessionCompactRequest struct {
	SessionID SessionID `path:"sessionID" required:"true"`
	Body      SessionCompactRequestBody
}

// SessionCompactResponse is the 200 response for session.compact.
type SessionCompactResponse struct {
	Body SessionCompactResponseBody
}

var SessionCompactOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/session/{sessionID}/compact",
	OperationID: "session.compact",
	Summary:     "Compact session",
	Tags:        []string{"session"},
}

// SessionCreateRequestBody is the request body of session.create.
type SessionCreateRequestBody struct {
	Team        string             `json:"team,omitempty"`
	Agent       *AgentID           `json:"agent,omitempty"`
	ID          *SessionID         `json:"id,omitempty"`
	Location    *LocationPublicRef `json:"location,omitempty"`
	Metadata    *SessionMetadata   `json:"metadata,omitempty"`
	Model       *ModelRef          `json:"model,omitempty"`
	ParentID    *SessionID         `json:"parentID,omitempty"`
	Permissions *PermissionRuleset `json:"permissions,omitempty"`
	Title       *string            `json:"title,omitempty"`
}

// SessionCreateRequest is the request for POST /api/session.
type SessionCreateRequest struct {
	Body SessionCreateRequestBody
}

// SessionCreateResponse is the 200 response for session.create.
type SessionCreateResponse struct {
	Body SessionCreateResponseBody
}

var SessionCreateOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/session",
	OperationID: "session.create",
	Summary:     "Create session",
	Tags:        []string{"session"},
}

// SessionDiffRequest is the request for GET /api/session/{sessionID}/diff.
type SessionDiffRequest struct {
	SessionID SessionID        `path:"sessionID" required:"true"`
	From      SessionMessageID `query:"from"`
	To        SessionMessageID `query:"to"`
	Context   string           `query:"context"`
}

// SessionDiffResponse is the 200 response for session.diff.
type SessionDiffResponse struct {
	Body SessionDiffResponseBody
}

var SessionDiffOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/session/{sessionID}/diff",
	OperationID: "session.diff",
	Summary:     "Diff session turns",
	Tags:        []string{"session"},
}

// SessionFormCancelRequest is the request for DELETE /api/session/{sessionID}/form/{formID}.
type SessionFormCancelRequest struct {
	SessionID string `path:"sessionID" required:"true"`
	FormID    FormID `path:"formID" required:"true"`
	Message   string `query:"message"`
}

// SessionFormCancelResponse is the empty session.form.cancel response.
type SessionFormCancelResponse struct{}

var SessionFormCancelOp = huma.Operation{
	Method:      http.MethodDelete,
	Path:        "/api/session/{sessionID}/form/{formID}",
	OperationID: "session.form.cancel",
	Summary:     "Cancel form",
	Tags:        []string{"session"},
}

// SessionFormListRequest is the request for GET /api/session/{sessionID}/form.
type SessionFormListRequest struct {
	SessionID string `path:"sessionID" required:"true"`
}

// SessionFormListResponse is the 200 response for session.form.list.
type SessionFormListResponse struct {
	Body SessionFormListResponseBody
}

var SessionFormListOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/session/{sessionID}/form",
	OperationID: "session.form.list",
	Summary:     "List session forms",
	Tags:        []string{"session"},
}

// SessionFormReplyRequest is the request for POST /api/session/{sessionID}/form/{formID}/reply.
type SessionFormReplyRequest struct {
	SessionID string `path:"sessionID" required:"true"`
	FormID    FormID `path:"formID" required:"true"`
	Body      FormReply
}

// SessionFormReplyResponse is the empty session.form.reply response.
type SessionFormReplyResponse struct{}

var SessionFormReplyOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/session/{sessionID}/form/{formID}/reply",
	OperationID: "session.form.reply",
	Summary:     "Reply to form",
	Tags:        []string{"session"},
}

// SessionGenerateTurn is one prior ephemeral user/assistant turn passed to
// session.generate for multi-turn /btw side conversations.
type SessionGenerateTurn struct {
	Role    string `json:"role" enum:"user,assistant"`
	Content string `json:"content"`
}

// SessionGenerateRequestBody is the request body of session.generate.
type SessionGenerateRequestBody struct {
	Prompt  string                `json:"prompt"`
	History []SessionGenerateTurn `json:"history,omitempty"`
}

// SessionGenerateRequest is the request for POST /api/session/{sessionID}/generate.
type SessionGenerateRequest struct {
	SessionID SessionID `path:"sessionID" required:"true"`
	Body      SessionGenerateRequestBody
}

// SessionGenerateResponse2Body is the 200 body of session.generate.
type SessionGenerateResponse2Body = SessionGenerateResponse

// SessionGenerateResponse2 is the 200 response for session.generate.
type SessionGenerateResponse2 struct {
	Body SessionGenerateResponse2Body
}

var SessionGenerateOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/session/{sessionID}/generate",
	OperationID: "session.generate",
	Summary:     "Generate text from session context",
	Tags:        []string{"session"},
}

// SessionGetRequest is the request for GET /api/session/{sessionID}.
type SessionGetRequest struct {
	SessionID SessionID `path:"sessionID" required:"true"`
}

// SessionGetResponse is the 200 response for session.get.
type SessionGetResponse struct {
	Body SessionGetResponseBody
}

var SessionGetOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/session/{sessionID}",
	OperationID: "session.get",
	Summary:     "Get session",
	Tags:        []string{"session"},
}

// SessionInboxCancelRequest is the request for DELETE /api/session/{sessionID}/inbox/{inboxID}.
type SessionInboxCancelRequest struct {
	SessionID SessionID        `path:"sessionID" required:"true"`
	InboxID   SessionMessageID `path:"inboxID" required:"true"`
}

// SessionInboxCancelResponse is the empty session.inbox.cancel response.
type SessionInboxCancelResponse struct{}

var SessionInboxCancelOp = huma.Operation{
	Method:      http.MethodDelete,
	Path:        "/api/session/{sessionID}/inbox/{inboxID}",
	OperationID: "session.inbox.cancel",
	Summary:     "Cancel inbox input",
	Tags:        []string{"session"},
}

// SessionInboxListRequest is the request for GET /api/session/{sessionID}/inbox.
type SessionInboxListRequest struct {
	SessionID SessionID `path:"sessionID" required:"true"`
}

// SessionInboxListResponse is the 200 response for session.inbox.list.
type SessionInboxListResponse struct {
	Body SessionInboxListResponseBody
}

var SessionInboxListOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/session/{sessionID}/inbox",
	OperationID: "session.inbox.list",
	Summary:     "List session inbox",
	Tags:        []string{"session"},
}

// SessionInboxUpdateRequestBody is the request body of session.inbox.update.
type SessionInboxUpdateRequestBody struct {
	Delivery SessionInboxDelivery `json:"delivery"`
}

// SessionInboxUpdateRequest is the request for PATCH /api/session/{sessionID}/inbox/{inboxID}.
type SessionInboxUpdateRequest struct {
	SessionID SessionID        `path:"sessionID" required:"true"`
	InboxID   SessionMessageID `path:"inboxID" required:"true"`
	Body      SessionInboxUpdateRequestBody
}

// SessionInboxUpdateResponse is the empty session.inbox.update response.
type SessionInboxUpdateResponse struct{}

var SessionInboxUpdateOp = huma.Operation{
	Method:      http.MethodPatch,
	Path:        "/api/session/{sessionID}/inbox/{inboxID}",
	OperationID: "session.inbox.update",
	Summary:     "Update inbox item",
	Tags:        []string{"session"},
}

// SessionInterruptRequest is the request for POST /api/session/{sessionID}/interrupt.
type SessionInterruptRequest struct {
	SessionID SessionID `path:"sessionID" required:"true"`
	Resume    string    `query:"resume"`
}

// SessionInterruptResponse2Body is the 200 body of session.interrupt.
type SessionInterruptResponse2Body = SessionInterruptResponse

// SessionInterruptResponse2 is the 200 response for session.interrupt.
type SessionInterruptResponse2 struct {
	Body SessionInterruptResponse2Body
}

var SessionInterruptOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/session/{sessionID}/interrupt",
	OperationID: "session.interrupt",
	Summary:     "Interrupt session execution",
	Tags:        []string{"session"},
}

// SessionListRequest is the request for GET /api/session.
type SessionListRequest struct {
	Limit     string         `query:"limit"`
	Order     string         `query:"order"`
	Search    string         `query:"search"`
	ParentID  SessionID      `query:"parentID"`
	Archived  string         `query:"archived"`
	Directory AbsolutePath   `query:"directory"`
	Project   ProjectID      `query:"project"`
	Subpath   RelativePath   `query:"subpath"`
	Cursor    SessionsCursor `query:"cursor"`
}

// SessionListResponseBody is the 200 body of session.list.
type SessionListResponseBody = SessionsResponse

// SessionListResponse is the 200 response for session.list.
type SessionListResponse struct {
	Body SessionListResponseBody
}

var SessionListOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/session",
	OperationID: "session.list",
	Summary:     "List sessions",
	Tags:        []string{"session"},
}

// SessionMessageGetRequest is the request for GET /api/session/{sessionID}/message/{messageID}.
type SessionMessageGetRequest struct {
	SessionID SessionID        `path:"sessionID" required:"true"`
	MessageID SessionMessageID `path:"messageID" required:"true"`
}

// SessionMessageGetResponse is the 200 response for session.message.get.
type SessionMessageGetResponse struct {
	Body SessionMessageGetResponseBody
}

var SessionMessageGetOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/session/{sessionID}/message/{messageID}",
	OperationID: "session.message.get",
	Summary:     "Get session message",
	Tags:        []string{"session"},
}

// SessionMessageListRequest is the request for GET /api/session/{sessionID}/message.
type SessionMessageListRequest struct {
	SessionID SessionID `path:"sessionID" required:"true"`
	Limit     string    `query:"limit"`
	Order     string    `query:"order"`
	Cursor    string    `query:"cursor"`
	Type      string    `query:"type"`
}

// SessionMessageListResponseBody is the 200 body of session.message.list.
type SessionMessageListResponseBody = SessionMessagesResponse

// SessionMessageListResponse is the 200 response for session.message.list.
type SessionMessageListResponse struct {
	Body SessionMessageListResponseBody
}

var SessionMessageListOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/session/{sessionID}/message",
	OperationID: "session.message.list",
	Summary:     "Get session messages",
	Tags:        []string{"session"},
}

// SessionMoveRequestBody is the request body of session.move.
type SessionMoveRequestBody struct {
	Delivery  *SessionInboxDelivery `json:"delivery,omitempty"`
	Directory AbsolutePath          `json:"directory"`
}

// SessionMoveRequest is the request for POST /api/session/{sessionID}/move.
type SessionMoveRequest struct {
	SessionID SessionID `path:"sessionID" required:"true"`
	Body      SessionMoveRequestBody
}

// SessionMoveResponse is the empty session.move response.
type SessionMoveResponse struct{}

var SessionMoveOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/session/{sessionID}/move",
	OperationID: "session.move",
	Summary:     "Move session",
	Tags:        []string{"session"},
}

// SessionPromptRequestBody is the request body of session.prompt.
type SessionPromptRequestBody struct {
	Agents   []PromptAgentAttachment      `json:"agents,omitempty"`
	Delivery *SessionInboxDelivery        `json:"delivery,omitempty"`
	Files    []PromptInputFileAttachment  `json:"files,omitempty"`
	ID       *SessionMessageID            `json:"id,omitempty"`
	Metadata map[string]any               `json:"metadata,omitempty"`
	Resume   *bool                        `json:"resume,omitempty"`
	Skills   []PromptInputSkillAttachment `json:"skills,omitempty"`
	Text     string                       `json:"text"`
}

// SessionPromptRequest is the request for POST /api/session/{sessionID}/prompt.
type SessionPromptRequest struct {
	SessionID SessionID `path:"sessionID" required:"true"`
	Body      SessionPromptRequestBody
}

// SessionPromptResponse is the 200 response for session.prompt.
type SessionPromptResponse struct {
	Body SessionPromptResponseBody
}

var SessionPromptOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/session/{sessionID}/prompt",
	OperationID: "session.prompt",
	Summary:     "Send message",
	Tags:        []string{"session"},
}

// SessionRemoveRequest is the request for DELETE /api/session/{sessionID}.
type SessionRemoveRequest struct {
	SessionID SessionID `path:"sessionID" required:"true"`
}

// SessionRemoveResponse is the empty session.remove response.
type SessionRemoveResponse struct{}

var SessionRemoveOp = huma.Operation{
	Method:      http.MethodDelete,
	Path:        "/api/session/{sessionID}",
	OperationID: "session.remove",
	Summary:     "Delete session",
	Tags:        []string{"session"},
}

// SessionRevertClearRequest is the request for DELETE /api/session/{sessionID}/revert.
type SessionRevertClearRequest struct {
	SessionID SessionID `path:"sessionID" required:"true"`
}

// SessionRevertClearResponse is the empty session.revert.clear response.
type SessionRevertClearResponse struct{}

var SessionRevertClearOp = huma.Operation{
	Method:      http.MethodDelete,
	Path:        "/api/session/{sessionID}/revert",
	OperationID: "session.revert.clear",
	Summary:     "Clear staged revert",
	Tags:        []string{"session"},
}

// SessionRevertCommitRequest is the request for POST /api/session/{sessionID}/revert/commit.
type SessionRevertCommitRequest struct {
	SessionID SessionID `path:"sessionID" required:"true"`
}

// SessionRevertCommitResponse is the empty session.revert.commit response.
type SessionRevertCommitResponse struct{}

var SessionRevertCommitOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/session/{sessionID}/revert/commit",
	OperationID: "session.revert.commit",
	Summary:     "Commit staged revert",
	Tags:        []string{"session"},
}

// SessionRevertStageRequestBody is the request body of session.revert.stage.
type SessionRevertStageRequestBody struct {
	Files     *bool            `json:"files,omitempty"`
	MessageID SessionMessageID `json:"messageID"`
}

// SessionRevertStageRequest is the request for POST /api/session/{sessionID}/revert/stage.
type SessionRevertStageRequest struct {
	SessionID SessionID `path:"sessionID" required:"true"`
	Body      SessionRevertStageRequestBody
}

// SessionRevertStageResponse is the 200 response for session.revert.stage.
type SessionRevertStageResponse struct {
	Body SessionRevertStageResponseBody
}

var SessionRevertStageOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/session/{sessionID}/revert/stage",
	OperationID: "session.revert.stage",
	Summary:     "Stage session revert",
	Tags:        []string{"session"},
}

// SessionShellRequestBody is the request body of session.shell.
type SessionShellRequestBody struct {
	Command string  `json:"command"`
	ID      *string `json:"id,omitempty"`
}

// SessionShellRequest is the request for POST /api/session/{sessionID}/shell.
type SessionShellRequest struct {
	SessionID SessionID `path:"sessionID" required:"true"`
	Body      SessionShellRequestBody
}

// SessionShellResponse is the empty session.shell response.
type SessionShellResponse struct{}

var SessionShellOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/session/{sessionID}/shell",
	OperationID: "session.shell",
	Summary:     "Run a shell command in a session",
	Tags:        []string{"session"},
}

// SessionSwitchAgentRequestBody is the request body of session.switchAgent.
type SessionSwitchAgentRequestBody struct {
	Agent AgentID `json:"agent"`
}

// SessionSwitchAgentRequest is the request for POST /api/session/{sessionID}/agent.
type SessionSwitchAgentRequest struct {
	SessionID SessionID `path:"sessionID" required:"true"`
	Body      SessionSwitchAgentRequestBody
}

// SessionSwitchAgentResponse is the empty session.switchAgent response.
type SessionSwitchAgentResponse struct{}

var SessionSwitchAgentOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/session/{sessionID}/agent",
	OperationID: "session.switchAgent",
	Summary:     "Switch session agent",
	Tags:        []string{"session"},
}

// SessionSwitchModelRequestBody is the request body of session.switchModel.
type SessionSwitchModelRequestBody struct {
	Model ModelRef `json:"model"`
}

// SessionSwitchModelRequest is the request for POST /api/session/{sessionID}/model.
type SessionSwitchModelRequest struct {
	SessionID SessionID `path:"sessionID" required:"true"`
	Body      SessionSwitchModelRequestBody
}

// SessionSwitchModelResponse is the empty session.switchModel response.
type SessionSwitchModelResponse struct{}

var SessionSwitchModelOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/session/{sessionID}/model",
	OperationID: "session.switchModel",
	Summary:     "Switch session model",
	Tags:        []string{"session"},
}

// SessionUpdateRequestBody is the request body of session.update.
type SessionUpdateRequestBody struct {
	Archived    *bool              `json:"archived,omitempty"`
	Metadata    *SessionMetadata   `json:"metadata,omitempty"`
	Permissions *PermissionRuleset `json:"permissions,omitempty"`
	Title       *string            `json:"title,omitempty"`
}

// SessionUpdateRequest is the request for PATCH /api/session/{sessionID}.
type SessionUpdateRequest struct {
	SessionID SessionID `path:"sessionID" required:"true"`
	Body      SessionUpdateRequestBody
}

// SessionUpdateResponse is the empty session.update response.
type SessionUpdateResponse struct{}

var SessionUpdateOp = huma.Operation{
	Method:      http.MethodPatch,
	Path:        "/api/session/{sessionID}",
	OperationID: "session.update",
	Summary:     "Update session",
	Tags:        []string{"session"},
}

// SessionViewRequestBody is the request body of session.view.
type SessionViewRequestBody struct {
	Idle float64 `json:"idle"`
}

// SessionViewRequest is the request for POST /api/session/{sessionID}/view.
type SessionViewRequest struct {
	SessionID SessionID `path:"sessionID" required:"true"`
	Body      SessionViewRequestBody
}

// SessionViewResponse is the empty session.view response.
type SessionViewResponse struct{}

var SessionViewOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/session/{sessionID}/view",
	OperationID: "session.view",
	Summary:     "View session",
	Tags:        []string{"session"},
}
