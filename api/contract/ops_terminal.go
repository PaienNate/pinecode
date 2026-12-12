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
	ID        string              `json:"id"`
	Directory string              `json:"directory"`
	Title     string              `json:"title"`
	Shell     string              `json:"shell"`
	ShellPath string              `json:"shellPath"`
	Status    TerminalStatus      `json:"status" enum:"starting,running,exited,closed"`
	Cols      int                 `json:"cols"`
	Rows      int                 `json:"rows"`
	PID       int                 `json:"pid"`
	ExitCode  int                 `json:"exitCode"`
	Time      TerminalSessionTime `json:"time"`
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
