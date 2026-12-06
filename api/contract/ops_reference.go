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

// RegisterReference mounts the reference operations. Every handler goes through the
// dispatcher, so an operation that is not implemented yet still answers with
// a valid, empty body instead of a 404 the UI cannot render.
func RegisterReference(api huma.API, h Handler) {
	huma.Register(api, ReferenceListOp, wrap[ReferenceListRequest, ReferenceListResponse]("reference.list", h))
}

// ReferenceListRequest is the request for GET /api/reference.
type ReferenceListRequest struct {
	LocationDirectory string `query:"location[directory]"`
}

// ReferenceListResponse is the 200 response for reference.list.
type ReferenceListResponse struct {
	Body ReferenceListResponseBody
}

var ReferenceListOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/reference",
	OperationID: "reference.list",
	Summary:     "List references",
	Tags:        []string{"reference"},
}
