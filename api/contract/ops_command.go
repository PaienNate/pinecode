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

// RegisterCommand mounts the command operations. Every handler goes through the
// dispatcher, so an operation that is not implemented yet still answers with
// a valid, empty body instead of a 404 the UI cannot render.
func RegisterCommand(api huma.API, h Handler) {
	huma.Register(api, CommandListOp, wrap[CommandListRequest, CommandListResponse]("command.list", h))
}

// CommandListRequest is the request for GET /api/command.
type CommandListRequest struct {
	LocationDirectory string `query:"location[directory]"`
}

// CommandListResponse is the 200 response for command.list.
type CommandListResponse struct {
	Body CommandListResponseBody
}

var CommandListOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/command",
	OperationID: "command.list",
	Summary:     "List commands",
	Tags:        []string{"command"},
}
