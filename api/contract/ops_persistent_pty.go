// These types are the wire contract the web UI expects, and this package is the
// authority the TypeScript client is generated from: the UI is built out of what
// this package serves. Field names, optionality and shapes must match the
// frontend exactly, because it deserialises them without a schema check: a
// renamed field fails silently in the browser.

package contract

import (
	"github.com/danielgtaylor/huma/v2"
	"net/http"
)

// RegisterPersistentPty mounts the persistentPty operations. Every handler goes through the
// dispatcher, so an operation that is not implemented yet still answers with
// a valid, empty body instead of a 404 the UI cannot render.
func RegisterPersistentPty(api huma.API, h Handler) {
	huma.Register(api, ExperimentalPersistentPtyConnectTokenOp, wrap[ExperimentalPersistentPtyConnectTokenRequest, ExperimentalPersistentPtyConnectTokenResponse]("experimental.persistentPty.connectToken", h))
	huma.Register(api, ExperimentalPersistentPtyCreateOp, wrap[ExperimentalPersistentPtyCreateRequest, ExperimentalPersistentPtyCreateResponse]("experimental.persistentPty.create", h))
	huma.Register(api, ExperimentalPersistentPtyHandoffOp, wrap[ExperimentalPersistentPtyHandoffRequest, ExperimentalPersistentPtyHandoffResponse]("experimental.persistentPty.handoff", h))
	huma.Register(api, ExperimentalPersistentPtyListOp, wrap[ExperimentalPersistentPtyListRequest, ExperimentalPersistentPtyListResponse]("experimental.persistentPty.list", h))
	huma.Register(api, ExperimentalPersistentPtyRemoveOp, wrap[ExperimentalPersistentPtyRemoveRequest, ExperimentalPersistentPtyRemoveResponse]("experimental.persistentPty.remove", h))
	huma.Register(api, ExperimentalPersistentPtyShutdownOp, wrap[ExperimentalPersistentPtyShutdownRequest, ExperimentalPersistentPtyShutdownResponse]("experimental.persistentPty.shutdown", h))
	huma.Register(api, ExperimentalPersistentPtySnapshotOp, wrap[ExperimentalPersistentPtySnapshotRequest, ExperimentalPersistentPtySnapshotResponse]("experimental.persistentPty.snapshot", h))
	huma.Register(api, ExperimentalPersistentPtyUpdateOp, wrap[ExperimentalPersistentPtyUpdateRequest, ExperimentalPersistentPtyUpdateResponse]("experimental.persistentPty.update", h))
}

// ExperimentalPersistentPtyConnectTokenRequest is the request for POST /api/experimental/persistent-pty/{ptyID}/connect-token.
type ExperimentalPersistentPtyConnectTokenRequest struct {
	PTYID           PtyID  `path:"ptyID" required:"true"`
	XOpencodeTicket string `header:"x-opencode-ticket"`
}

// ExperimentalPersistentPtyConnectTokenResponse is the 200 response for experimental.persistentPty.connectToken.
type ExperimentalPersistentPtyConnectTokenResponse struct {
	Body ExperimentalPersistentPtyConnectTokenResponseBody
}

var ExperimentalPersistentPtyConnectTokenOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/experimental/persistent-pty/{ptyID}/connect-token",
	OperationID: "experimental.persistentPty.connectToken",
	Tags:        []string{"persistentPty"},
}

// ExperimentalPersistentPtyCreateRequest is the request for POST /api/experimental/session/{sessionID}/terminal.
type ExperimentalPersistentPtyCreateRequest struct {
	SessionID SessionID `path:"sessionID" required:"true"`
	Body      PersistentPtyCreateInput
}

// ExperimentalPersistentPtyCreateResponse is the 200 response for experimental.persistentPty.create.
type ExperimentalPersistentPtyCreateResponse struct {
	Body ExperimentalPersistentPtyCreateResponseBody
}

var ExperimentalPersistentPtyCreateOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/experimental/session/{sessionID}/terminal",
	OperationID: "experimental.persistentPty.create",
	Tags:        []string{"persistentPty"},
}

// ExperimentalPersistentPtyHandoffRequest is the request for POST /api/experimental/persistent-pty/handoff.
type ExperimentalPersistentPtyHandoffRequest struct {
	_ struct{} `json:"-"`
}

// ExperimentalPersistentPtyHandoffResponse is the 200 response for experimental.persistentPty.handoff.
type ExperimentalPersistentPtyHandoffResponse struct {
	Body ExperimentalPersistentPtyHandoffResponseBody
}

var ExperimentalPersistentPtyHandoffOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/experimental/persistent-pty/handoff",
	OperationID: "experimental.persistentPty.handoff",
	Tags:        []string{"persistentPty"},
}

// ExperimentalPersistentPtyListRequest is the request for GET /api/experimental/session/{sessionID}/terminal.
type ExperimentalPersistentPtyListRequest struct {
	SessionID SessionID `path:"sessionID" required:"true"`
}

// ExperimentalPersistentPtyListResponse is the 200 response for experimental.persistentPty.list.
type ExperimentalPersistentPtyListResponse struct {
	Body ExperimentalPersistentPtyListResponseBody
}

var ExperimentalPersistentPtyListOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/experimental/session/{sessionID}/terminal",
	OperationID: "experimental.persistentPty.list",
	Tags:        []string{"persistentPty"},
}

// ExperimentalPersistentPtyRemoveRequest is the request for DELETE /api/experimental/persistent-pty/{ptyID}.
type ExperimentalPersistentPtyRemoveRequest struct {
	PTYID PtyID `path:"ptyID" required:"true"`
}

// ExperimentalPersistentPtyRemoveResponse is the empty experimental.persistentPty.remove response.
type ExperimentalPersistentPtyRemoveResponse struct{}

var ExperimentalPersistentPtyRemoveOp = huma.Operation{
	Method:      http.MethodDelete,
	Path:        "/api/experimental/persistent-pty/{ptyID}",
	OperationID: "experimental.persistentPty.remove",
	Tags:        []string{"persistentPty"},
}

// ExperimentalPersistentPtyShutdownRequest is the request for POST /api/experimental/persistent-pty/shutdown.
type ExperimentalPersistentPtyShutdownRequest struct {
	_ struct{} `json:"-"`
}

// ExperimentalPersistentPtyShutdownResponse is the empty experimental.persistentPty.shutdown response.
type ExperimentalPersistentPtyShutdownResponse struct{}

var ExperimentalPersistentPtyShutdownOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/experimental/persistent-pty/shutdown",
	OperationID: "experimental.persistentPty.shutdown",
	Tags:        []string{"persistentPty"},
}

// ExperimentalPersistentPtySnapshotRequest is the request for GET /api/experimental/persistent-pty/{ptyID}/snapshot.
type ExperimentalPersistentPtySnapshotRequest struct {
	PTYID PtyID `path:"ptyID" required:"true"`
}

// ExperimentalPersistentPtySnapshotResponse is the 200 response for experimental.persistentPty.snapshot.
type ExperimentalPersistentPtySnapshotResponse struct {
	Body ExperimentalPersistentPtySnapshotResponseBody
}

var ExperimentalPersistentPtySnapshotOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/experimental/persistent-pty/{ptyID}/snapshot",
	OperationID: "experimental.persistentPty.snapshot",
	Tags:        []string{"persistentPty"},
}

// ExperimentalPersistentPtyUpdateRequest is the request for PUT /api/experimental/persistent-pty/{ptyID}.
type ExperimentalPersistentPtyUpdateRequest struct {
	PTYID PtyID `path:"ptyID" required:"true"`
	Body  PersistentPtyUpdateInput
}

// ExperimentalPersistentPtyUpdateResponse is the 200 response for experimental.persistentPty.update.
type ExperimentalPersistentPtyUpdateResponse struct {
	Body ExperimentalPersistentPtyUpdateResponseBody
}

var ExperimentalPersistentPtyUpdateOp = huma.Operation{
	Method:      http.MethodPut,
	Path:        "/api/experimental/persistent-pty/{ptyID}",
	OperationID: "experimental.persistentPty.update",
	Tags:        []string{"persistentPty"},
}
