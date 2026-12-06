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

// RegisterPermission mounts the permission operations. Every handler goes through the
// dispatcher, so an operation that is not implemented yet still answers with
// a valid, empty body instead of a 404 the UI cannot render.
func RegisterPermission(api huma.API, h Handler) {
	huma.Register(api, PermissionRequestListOp, wrap[PermissionRequestListRequest, PermissionRequestListResponse]("permission.request.list", h))
	huma.Register(api, PermissionSavedListOp, wrap[PermissionSavedListRequest, PermissionSavedListResponse]("permission.saved.list", h))
	huma.Register(api, SessionPermissionListOp, wrap[SessionPermissionListRequest, SessionPermissionListResponse]("session.permission.list", h))
	huma.Register(api, SessionPermissionReplyOp, wrap[SessionPermissionReplyRequest, SessionPermissionReplyResponse]("session.permission.reply", h))
}

// PermissionRequestListRequest is the request for GET /api/permission/request.
type PermissionRequestListRequest struct {
	LocationDirectory string `query:"location[directory]"`
}

// PermissionRequestListResponse is the 200 response for permission.request.list.
type PermissionRequestListResponse struct {
	Body PermissionRequestListResponseBody
}

var PermissionRequestListOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/permission/request",
	OperationID: "permission.request.list",
	Summary:     "List pending permission requests",
	Tags:        []string{"permission"},
}

// PermissionSavedListRequest is the request for GET /api/permission/saved.
type PermissionSavedListRequest struct {
	ProjectID ProjectID `query:"projectID"`
}

// PermissionSavedListResponse is the 200 response for permission.saved.list.
type PermissionSavedListResponse struct {
	Body PermissionSavedListResponseBody
}

var PermissionSavedListOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/permission/saved",
	OperationID: "permission.saved.list",
	Summary:     "List saved permissions",
	Tags:        []string{"permission"},
}

// SessionPermissionListRequest is the request for GET /api/session/{sessionID}/permission.
type SessionPermissionListRequest struct {
	SessionID SessionID `path:"sessionID" required:"true"`
}

// SessionPermissionListResponse is the 200 response for session.permission.list.
type SessionPermissionListResponse struct {
	Body SessionPermissionListResponseBody
}

var SessionPermissionListOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/session/{sessionID}/permission",
	OperationID: "session.permission.list",
	Summary:     "List session permission requests",
	Tags:        []string{"permission"},
}

// SessionPermissionReplyRequestBody is the request body of session.permission.reply.
type SessionPermissionReplyRequestBody struct {
	Decision PermissionReply `json:"decision"`
	Message  *string         `json:"message,omitempty"`
}

// SessionPermissionReplyRequest is the request for POST /api/session/{sessionID}/permission/{requestID}/reply.
type SessionPermissionReplyRequest struct {
	SessionID SessionID    `path:"sessionID" required:"true"`
	RequestID PermissionID `path:"requestID" required:"true"`
	Body      SessionPermissionReplyRequestBody
}

// SessionPermissionReplyResponse is the empty session.permission.reply response.
type SessionPermissionReplyResponse struct{}

var SessionPermissionReplyOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/session/{sessionID}/permission/{requestID}/reply",
	OperationID: "session.permission.reply",
	Summary:     "Reply to pending permission request",
	Tags:        []string{"permission"},
}
