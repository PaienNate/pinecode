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

// RegisterShell mounts the shell operations. Every handler goes through the
// dispatcher, so an operation that is not implemented yet still answers with
// a valid, empty body instead of a 404 the UI cannot render.
func RegisterShell(api huma.API, h Handler) {
	huma.Register(api, ShellGetOp, wrap[ShellGetRequest, ShellGetResponse]("shell.get", h))
	huma.Register(api, ShellListOp, wrap[ShellListRequest, ShellListResponse]("shell.list", h))
	huma.Register(api, ShellOutputOp, wrap[ShellOutputRequest, ShellOutputResponse]("shell.output", h))
	huma.Register(api, ShellRemoveOp, wrap[ShellRemoveRequest, ShellRemoveResponse]("shell.remove", h))
}

// ShellGetRequest is the request for GET /api/shell/{id}.
type ShellGetRequest struct {
	ID                ShellID `path:"id" required:"true"`
	LocationDirectory string  `query:"location[directory]"`
}

// ShellGetResponse is the 200 response for shell.get.
type ShellGetResponse struct {
	Body ShellGetResponseBody
}

var ShellGetOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/shell/{id}",
	OperationID: "shell.get",
	Summary:     "Get shell command",
	Tags:        []string{"shell"},
}

// ShellListRequest is the request for GET /api/shell.
type ShellListRequest struct {
	LocationDirectory string `query:"location[directory]"`
}

// ShellListResponse is the 200 response for shell.list.
type ShellListResponse struct {
	Body ShellListResponseBody
}

var ShellListOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/shell",
	OperationID: "shell.list",
	Summary:     "List running shell commands",
	Tags:        []string{"shell"},
}

// ShellOutputRequest is the request for GET /api/shell/{id}/output.
type ShellOutputRequest struct {
	ID                ShellID `path:"id" required:"true"`
	LocationDirectory string  `query:"location[directory]"`
	Cursor            string  `query:"cursor"`
	Limit             string  `query:"limit"`
}

// ShellOutputResponse is the 200 response for shell.output.
type ShellOutputResponse struct {
	Body ShellOutputResponseBody
}

var ShellOutputOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/shell/{id}/output",
	OperationID: "shell.output",
	Summary:     "Read shell output",
	Tags:        []string{"shell"},
}

// ShellRemoveRequest is the request for DELETE /api/shell/{id}.
type ShellRemoveRequest struct {
	ID                ShellID `path:"id" required:"true"`
	LocationDirectory string  `query:"location[directory]"`
}

// ShellRemoveResponse is the empty shell.remove response.
type ShellRemoveResponse struct{}

var ShellRemoveOp = huma.Operation{
	Method:      http.MethodDelete,
	Path:        "/api/shell/{id}",
	OperationID: "shell.remove",
	Summary:     "Remove shell command",
	Tags:        []string{"shell"},
}
