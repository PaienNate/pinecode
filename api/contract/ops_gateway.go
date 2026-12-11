// IM gateway channel and session-binding contract. Like every ops file here,
// these shapes are the authority the TypeScript client is generated from.

package contract

import (
	"net/http"

	"github.com/danielgtaylor/huma/v2"
)

// RegisterGateway mounts the IM gateway channel and binding operations.
func RegisterGateway(api huma.API, h Handler) {
	huma.Register(api, GatewayChannelListOp, wrap[GatewayChannelListRequest, GatewayChannelListResponse]("gateway.channel.list", h))
	huma.Register(api, GatewayChannelCreateOp, wrap[GatewayChannelCreateRequest, GatewayChannelResponse]("gateway.channel.create", h))
	huma.Register(api, GatewayChannelUpdateOp, wrap[GatewayChannelUpdateRequest, GatewayChannelResponse]("gateway.channel.update", h))
	huma.Register(api, GatewayChannelDeleteOp, wrap[GatewayChannelDeleteRequest, GatewayEmptyResponse]("gateway.channel.delete", h))
	huma.Register(api, GatewayChannelStartOp, wrap[GatewayChannelActionRequest, GatewayChannelStatusResponse]("gateway.channel.start", h))
	huma.Register(api, GatewayChannelStopOp, wrap[GatewayChannelActionRequest, GatewayChannelStatusResponse]("gateway.channel.stop", h))
	huma.Register(api, GatewayChannelTestOp, wrap[GatewayChannelTestRequest, GatewayChannelTestResponse]("gateway.channel.test", h))
	huma.Register(api, GatewayChannelShareOp, wrap[GatewayChannelActionRequest, GatewayChannelShareResponse]("gateway.channel.share", h))
	huma.Register(api, GatewayQQQRCreateOp, wrap[GatewayQQQRCreateRequest, GatewayQQQRCreateResponse]("gateway.qq.qr.create", h))
	huma.Register(api, GatewayQQQRPollOp, wrap[GatewayQQQRPollRequest, GatewayQQQRPollResponse]("gateway.qq.qr.poll", h))
	huma.Register(api, GatewayBindingListOp, wrap[GatewayBindingListRequest, GatewayBindingListResponse]("gateway.binding.list", h))
	huma.Register(api, GatewayBindingDeleteOp, wrap[GatewayBindingDeleteRequest, GatewayEmptyResponse]("gateway.binding.delete", h))
}

// GatewayChannelStatusInfo reports live connection status for one IM channel.
type GatewayChannelStatusInfo struct {
	ChannelID      string `json:"channelID"`
	Platform       string `json:"platform" enum:"feishu,dingtalk,qqbot"`
	State          string `json:"state" enum:"stopped,connecting,connected,error"`
	LastError      string `json:"lastError,omitempty"`
	ConnectedAt    int64  `json:"connectedAt,omitempty"`
	UpdatedAt      int64  `json:"updatedAt"`
	ActiveBindings int    `json:"activeBindings"`
}

// GatewayChannelInfo is the wire view of one configured IM channel.
// Secret fields are never returned in plaintext; hasSecret reports whether a secret is stored.
type GatewayChannelInfo struct {
	ID               string                   `json:"id"`
	Name             string                   `json:"name"`
	Platform         string                   `json:"platform" enum:"feishu,dingtalk,qqbot"`
	Enabled          bool                     `json:"enabled"`
	AppID            string                   `json:"appId"`
	HasSecret        bool                     `json:"hasSecret"`
	Options          map[string]any           `json:"options"`
	DefaultDirectory string                   `json:"defaultDirectory"`
	DefaultModel     string                   `json:"defaultModel"`
	PermissionPolicy string                   `json:"permissionPolicy" enum:"ask,auto"`
	GroupPolicy      string                   `json:"groupPolicy" enum:"mention,all,disabled"`
	AllowFrom        []string                 `json:"allowFrom"`
	WebhookPath      string                   `json:"webhookPath,omitempty"`
	Status           GatewayChannelStatusInfo `json:"status"`
	TimeCreated      int64                    `json:"timeCreated"`
	TimeUpdated      int64                    `json:"timeUpdated"`
}

// GatewayBindingInfo is the wire view of one IM chat-to-session binding.
type GatewayBindingInfo struct {
	ID                       string `json:"id"`
	ChannelID                string `json:"channelID"`
	ChannelName              string `json:"channelName"`
	Platform                 string `json:"platform" enum:"feishu,dingtalk,qqbot"`
	ScopeKey                 string `json:"scopeKey"`
	ChatID                   string `json:"chatID"`
	UserID                   string `json:"userID"`
	ChatTitle                string `json:"chatTitle"`
	SessionID                string `json:"sessionID"`
	Directory                string `json:"directory"`
	PermissionPolicyOverride string `json:"permissionPolicyOverride,omitempty"`
	LastActiveAt             int64  `json:"lastActiveAt"`
}

// GatewayEmptyResponse is the empty 200 response for delete operations.
type GatewayEmptyResponse struct{}

// GatewayChannelListRequest is the request for GET /api/gateway/channel.
type GatewayChannelListRequest struct {
	_ struct{} `json:"-"`
}

// GatewayChannelListResponseBody is the 200 body of gateway.channel.list.
type GatewayChannelListResponseBody struct {
	Data []GatewayChannelInfo `json:"data"`
}

// GatewayChannelListResponse is the 200 response for gateway.channel.list.
type GatewayChannelListResponse struct {
	Body GatewayChannelListResponseBody
}

var GatewayChannelListOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/gateway/channel",
	OperationID: "gateway.channel.list",
	Summary:     "List configured IM gateway channels and their live status",
	Tags:        []string{"gateway"},
}

// GatewayChannelWriteBody is the shared request payload for creating or updating an IM channel.
type GatewayChannelWriteBody struct {
	Name             string         `json:"name"`
	Platform         string         `json:"platform" enum:"feishu,dingtalk,qqbot"`
	Enabled          bool           `json:"enabled"`
	AppID            string         `json:"appId"`
	AppSecret        string         `json:"appSecret,omitempty"`
	QQBindTaskID     string         `json:"qqBindTaskId,omitempty"`
	Options          map[string]any `json:"options,omitempty"`
	DefaultDirectory string         `json:"defaultDirectory,omitempty"`
	DefaultModel     string         `json:"defaultModel,omitempty"`
	PermissionPolicy string         `json:"permissionPolicy,omitempty" enum:"ask,auto"`
	GroupPolicy      string         `json:"groupPolicy,omitempty" enum:"mention,all,disabled"`
	AllowFrom        []string       `json:"allowFrom,omitempty"`
}

// GatewayChannelCreateRequest is the request for POST /api/gateway/channel.
type GatewayChannelCreateRequest struct {
	Body GatewayChannelWriteBody
}

// GatewayChannelUpdateRequest is the request for PATCH /api/gateway/channel/{channelID}.
type GatewayChannelUpdateRequest struct {
	ChannelID string `path:"channelID" required:"true"`
	Body      GatewayChannelWriteBody
}

// GatewayChannelResponseBody wraps a single GatewayChannelInfo.
type GatewayChannelResponseBody struct {
	Data GatewayChannelInfo `json:"data"`
}

// GatewayChannelResponse is the 200 response for create/update channel.
type GatewayChannelResponse struct {
	Body GatewayChannelResponseBody
}

var GatewayChannelCreateOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/gateway/channel",
	OperationID: "gateway.channel.create",
	Summary:     "Create an IM gateway channel",
	Tags:        []string{"gateway"},
}

var GatewayChannelUpdateOp = huma.Operation{
	Method:      http.MethodPatch,
	Path:        "/api/gateway/channel/{channelID}",
	OperationID: "gateway.channel.update",
	Summary:     "Update an IM gateway channel",
	Tags:        []string{"gateway"},
}

// GatewayChannelDeleteRequest is the request for DELETE /api/gateway/channel/{channelID}.
type GatewayChannelDeleteRequest struct {
	ChannelID string `path:"channelID" required:"true"`
}

var GatewayChannelDeleteOp = huma.Operation{
	Method:      http.MethodDelete,
	Path:        "/api/gateway/channel/{channelID}",
	OperationID: "gateway.channel.delete",
	Summary:     "Delete an IM gateway channel",
	Tags:        []string{"gateway"},
}

// GatewayChannelActionRequest is the request for start/stop channel actions.
type GatewayChannelActionRequest struct {
	ChannelID string `path:"channelID" required:"true"`
}

// GatewayChannelStatusResponseBody wraps one channel status.
type GatewayChannelStatusResponseBody struct {
	Data GatewayChannelStatusInfo `json:"data"`
}

// GatewayChannelStatusResponse is the 200 response for start/stop channel.
type GatewayChannelStatusResponse struct {
	Body GatewayChannelStatusResponseBody
}

var GatewayChannelStartOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/gateway/channel/{channelID}/start",
	OperationID: "gateway.channel.start",
	Summary:     "Start an IM gateway channel",
	Tags:        []string{"gateway"},
}

var GatewayChannelStopOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/gateway/channel/{channelID}/stop",
	OperationID: "gateway.channel.stop",
	Summary:     "Stop an IM gateway channel",
	Tags:        []string{"gateway"},
}

// GatewayChannelTestBody tests connectivity for either an existing channelID or unsaved form values.
type GatewayChannelTestBody struct {
	ChannelID    string         `json:"channelID,omitempty"`
	Platform     string         `json:"platform,omitempty" enum:"feishu,dingtalk,qqbot"`
	AppID        string         `json:"appId,omitempty"`
	AppSecret    string         `json:"appSecret,omitempty"`
	QQBindTaskID string         `json:"qqBindTaskId,omitempty"`
	Options      map[string]any `json:"options,omitempty"`
}

// GatewayChannelTestRequest is the request for POST /api/gateway/channel/test.
type GatewayChannelTestRequest struct {
	Body GatewayChannelTestBody
}

// GatewayChannelTestResult reports whether the probe succeeded.
type GatewayChannelTestResult struct {
	OK      bool   `json:"ok"`
	Message string `json:"message,omitempty"`
}

// GatewayChannelTestResponseBody wraps GatewayChannelTestResult.
type GatewayChannelTestResponseBody struct {
	Data GatewayChannelTestResult `json:"data"`
}

// GatewayChannelTestResponse is the 200 response for gateway.channel.test.
type GatewayChannelTestResponse struct {
	Body GatewayChannelTestResponseBody
}

var GatewayChannelTestOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/gateway/channel/test",
	OperationID: "gateway.channel.test",
	Summary:     "Probe IM gateway channel credentials and connectivity",
	Tags:        []string{"gateway"},
}

// GatewayBindingListRequest is the request for GET /api/gateway/binding.
type GatewayBindingListRequest struct {
	ChannelID string `query:"channelID"`
}

// GatewayBindingListResponseBody wraps the list of bindings.
type GatewayBindingListResponseBody struct {
	Data []GatewayBindingInfo `json:"data"`
}

// GatewayBindingListResponse is the 200 response for gateway.binding.list.
type GatewayBindingListResponse struct {
	Body GatewayBindingListResponseBody
}

var GatewayBindingListOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/gateway/binding",
	OperationID: "gateway.binding.list",
	Summary:     "List IM gateway chat-to-session bindings",
	Tags:        []string{"gateway"},
}

// GatewayBindingDeleteRequest is the request for DELETE /api/gateway/binding/{bindingID}.
type GatewayBindingDeleteRequest struct {
	BindingID string `path:"bindingID" required:"true"`
}

var GatewayBindingDeleteOp = huma.Operation{
	Method:      http.MethodDelete,
	Path:        "/api/gateway/binding/{bindingID}",
	OperationID: "gateway.binding.delete",
	Summary:     "Remove an IM chat-to-session binding",
	Tags:        []string{"gateway"},
}

// GatewayChannelShareInfo contains a bot share/chat URL and its rendered QR PNG data URI.
type GatewayChannelShareInfo struct {
	URL     string `json:"url"`
	QRImage string `json:"qrImage"`
}

// GatewayChannelShareResponseBody wraps GatewayChannelShareInfo.
type GatewayChannelShareResponseBody struct {
	Data GatewayChannelShareInfo `json:"data"`
}

// GatewayChannelShareResponse is the 200 response for gateway.channel.share.
type GatewayChannelShareResponse struct {
	Body GatewayChannelShareResponseBody
}

var GatewayChannelShareOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/gateway/channel/{channelID}/share",
	OperationID: "gateway.channel.share",
	Summary:     "Generate a scannable share/chat QR code for an IM bot channel",
	Tags:        []string{"gateway"},
}

// GatewayQQQRTask is the initial QR code payload returned by gateway.qq.qr.create.
type GatewayQQQRTask struct {
	TaskID     string `json:"taskID"`
	ConnectURL string `json:"connectURL"`
	QRImage    string `json:"qrImage"`
	Status     string `json:"status" enum:"pending,completed,expired"`
}

// GatewayQQQRCreateRequest is the request for POST /api/gateway/qq/qr.
type GatewayQQQRCreateRequest struct {
	_ struct{} `json:"-"`
}

// GatewayQQQRCreateResponseBody wraps GatewayQQQRTask.
type GatewayQQQRCreateResponseBody struct {
	Data GatewayQQQRTask `json:"data"`
}

// GatewayQQQRCreateResponse is the 200 response for gateway.qq.qr.create.
type GatewayQQQRCreateResponse struct {
	Body GatewayQQQRCreateResponseBody
}

var GatewayQQQRCreateOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/gateway/qq/qr",
	OperationID: "gateway.qq.qr.create",
	Summary:     "Create a QQ Official Bot QR code onboarding task",
	Tags:        []string{"gateway"},
}

// GatewayQQQRPollRequest is the request for GET /api/gateway/qq/qr/{taskID}.
type GatewayQQQRPollRequest struct {
	TaskID string `path:"taskID" required:"true"`
}

// GatewayQQQRPollResult reports the scan/authorization status of a QQ QR task.
type GatewayQQQRPollResult struct {
	TaskID    string `json:"taskID"`
	Status    string `json:"status" enum:"pending,completed,expired"`
	AppID     string `json:"appId,omitempty"`
	HasSecret bool   `json:"hasSecret"`
	Message   string `json:"message,omitempty"`
}

// GatewayQQQRPollResponseBody wraps GatewayQQQRPollResult.
type GatewayQQQRPollResponseBody struct {
	Data GatewayQQQRPollResult `json:"data"`
}

// GatewayQQQRPollResponse is the 200 response for gateway.qq.qr.poll.
type GatewayQQQRPollResponse struct {
	Body GatewayQQQRPollResponseBody
}

var GatewayQQQRPollOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/gateway/qq/qr/{taskID}",
	OperationID: "gateway.qq.qr.poll",
	Summary:     "Poll a QQ Official Bot QR code onboarding task",
	Tags:        []string{"gateway"},
}
