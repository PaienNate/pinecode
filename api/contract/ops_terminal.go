package contract

import (
	"net/http"

	"github.com/danielgtaylor/huma/v2"
)

// RegisterTerminal mounts the interactive PTY terminal operations.
func RegisterTerminal(api huma.API, h Handler) {
	huma.Register(api, TerminalListOp, wrap[TerminalListRequest, TerminalListResponse]("terminal.list", h))
	huma.Register(api, TerminalCreateOp, wrap[TerminalCreateRequest, TerminalCreateResponse]("terminal.create", h))
	huma.Register(api, TerminalUpdateOp, wrap[TerminalUpdateRequest, TerminalUpdateResponse]("terminal.update", h))
	huma.Register(api, TerminalDeleteOp, wrap[TerminalDeleteRequest, TerminalDeleteResponse]("terminal.delete", h))
	huma.Register(api, TerminalRestoreListOp, wrap[TerminalRestoreListRequest, TerminalRestoreListResponse]("terminal.restore.list", h))
	huma.Register(api, TerminalRestoreApplyOp, wrap[TerminalRestoreApplyRequest, TerminalRestoreApplyResponse]("terminal.restore.apply", h))
	huma.Register(api, TerminalRestoreClearOp, wrap[TerminalRestoreClearRequest, TerminalRestoreClearResponse]("terminal.restore.clear", h))
}

// TerminalStatus lists the lifecycle states of an interactive PTY terminal.
type TerminalStatus string

const (
	TerminalStatusStarting TerminalStatus = "starting"
	TerminalStatusRunning  TerminalStatus = "running"
	TerminalStatusExited   TerminalStatus = "exited"
	TerminalStatusClosed   TerminalStatus = "closed"
)

// TerminalSessionTime records Unix millisecond timestamps for a PTY terminal.
type TerminalSessionTime struct {
	Created    float64  `json:"created"`
	LastActive float64  `json:"lastActive"`
	Ended      *float64 `json:"ended,omitempty"`
}

// TerminalSession describes one live or recently exited interactive PTY terminal.
type TerminalSession struct {
	ID         string              `json:"id"`
	Directory  string              `json:"directory"`
	CurrentCWD string              `json:"currentCwd,omitempty"`
	Title      string              `json:"title"`
	Shell      string              `json:"shell"`
	ShellPath  string              `json:"shellPath"`
	Status     TerminalStatus      `json:"status" enum:"starting,running,exited,closed"`
	Cols       int                 `json:"cols"`
	Rows       int                 `json:"rows"`
	PID        int                 `json:"pid"`
	ExitCode   int                 `json:"exitCode"`
	Time       TerminalSessionTime `json:"time"`
}

// TerminalListRequest is the request for GET /api/terminal.
type TerminalListRequest struct {
	Directory string `query:"directory"`
}

// TerminalListResponseBody is the 200 body for terminal.list.
type TerminalListResponseBody struct {
	Data []TerminalSession `json:"data"`
}

// TerminalListResponse is the 200 response for terminal.list.
type TerminalListResponse struct {
	Body TerminalListResponseBody
}

var TerminalListOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/terminal",
	OperationID: "terminal.list",
	Summary:     "List interactive PTY terminals",
	Tags:        []string{"terminal"},
}

// TerminalCreateRequestBody is the JSON body for POST /api/terminal.
type TerminalCreateRequestBody struct {
	Directory string  `json:"directory"`
	Title     *string `json:"title,omitempty"`
	Shell     *string `json:"shell,omitempty"`
	Cols      *int    `json:"cols,omitempty"`
	Rows      *int    `json:"rows,omitempty"`
}

// TerminalCreateRequest is the request for POST /api/terminal.
type TerminalCreateRequest struct {
	Body TerminalCreateRequestBody
}

// TerminalCreateResponseBody is the 200 body for terminal.create.
type TerminalCreateResponseBody struct {
	Data TerminalSession `json:"data"`
}

// TerminalCreateResponse is the 200 response for terminal.create.
type TerminalCreateResponse struct {
	Body TerminalCreateResponseBody
}

var TerminalCreateOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/terminal",
	OperationID: "terminal.create",
	Summary:     "Create an interactive PTY terminal",
	Tags:        []string{"terminal"},
}

// TerminalUpdateRequestBody is the JSON body for PATCH /api/terminal/{id}.
type TerminalUpdateRequestBody struct {
	Title string `json:"title"`
}

// TerminalUpdateRequest is the request for PATCH /api/terminal/{id}.
type TerminalUpdateRequest struct {
	ID   string `path:"id" required:"true"`
	Body TerminalUpdateRequestBody
}

// TerminalUpdateResponseBody is the 200 body for terminal.update.
type TerminalUpdateResponseBody struct {
	Data TerminalSession `json:"data"`
}

// TerminalUpdateResponse is the 200 response for terminal.update.
type TerminalUpdateResponse struct {
	Body TerminalUpdateResponseBody
}

var TerminalUpdateOp = huma.Operation{
	Method:      http.MethodPatch,
	Path:        "/api/terminal/{id}",
	OperationID: "terminal.update",
	Summary:     "Rename an interactive PTY terminal",
	Tags:        []string{"terminal"},
}

// TerminalDeleteRequest is the request for DELETE /api/terminal/{id}.
type TerminalDeleteRequest struct {
	ID string `path:"id" required:"true"`
}

// TerminalDeleteResponse is the empty terminal.delete response.
type TerminalDeleteResponse struct{}

var TerminalDeleteOp = huma.Operation{
	Method:      http.MethodDelete,
	Path:        "/api/terminal/{id}",
	OperationID: "terminal.delete",
	Summary:     "Close and delete an interactive PTY terminal",
	Tags:        []string{"terminal"},
}

// TerminalRestoreEntry describes a saved terminal tab persisted across restarts.
type TerminalRestoreEntry struct {
	ID         string  `json:"id"`
	Directory  string  `json:"directory"`
	CurrentCWD string  `json:"currentCwd"`
	Title      string  `json:"title"`
	Shell      string  `json:"shell"`
	Cols       int     `json:"cols"`
	Rows       int     `json:"rows"`
	UpdatedAt  float64 `json:"updatedAt"`
}

// TerminalRestoreListRequest is the request for GET /api/terminal/restore.
type TerminalRestoreListRequest struct {
	Directory string `query:"directory"`
}

// TerminalRestoreListResponseBody is the 200 body for terminal.restore.list.
type TerminalRestoreListResponseBody struct {
	Data []TerminalRestoreEntry `json:"data"`
}

// TerminalRestoreListResponse is the 200 response for terminal.restore.list.
type TerminalRestoreListResponse struct {
	Body TerminalRestoreListResponseBody
}

var TerminalRestoreListOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/terminal/restore",
	OperationID: "terminal.restore.list",
	Summary:     "List persisted terminal tabs saved before restart",
	Tags:        []string{"terminal"},
}

// TerminalRestoreApplyRequestBody is the JSON body for POST /api/terminal/restore.
type TerminalRestoreApplyRequestBody struct {
	Directory string `json:"directory,omitempty"`
}

// TerminalRestoreApplyRequest is the request for POST /api/terminal/restore.
type TerminalRestoreApplyRequest struct {
	Body TerminalRestoreApplyRequestBody
}

// TerminalRestoreApplyResponseBody is the 200 body for terminal.restore.apply.
type TerminalRestoreApplyResponseBody struct {
	Data []TerminalSession `json:"data"`
}

// TerminalRestoreApplyResponse is the 200 response for terminal.restore.apply.
type TerminalRestoreApplyResponse struct {
	Body TerminalRestoreApplyResponseBody
}

var TerminalRestoreApplyOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/terminal/restore",
	OperationID: "terminal.restore.apply",
	Summary:     "Restore persisted terminal tabs in their saved directories",
	Tags:        []string{"terminal"},
}

// TerminalRestoreClearRequest is the request for DELETE /api/terminal/restore.
type TerminalRestoreClearRequest struct {
	Directory string `query:"directory"`
}

// TerminalRestoreClearResponse is the empty terminal.restore.clear response.
type TerminalRestoreClearResponse struct{}

var TerminalRestoreClearOp = huma.Operation{
	Method:      http.MethodDelete,
	Path:        "/api/terminal/restore",
	OperationID: "terminal.restore.clear",
	Summary:     "Discard saved terminal restore snapshots",
	Tags:        []string{"terminal"},
}
