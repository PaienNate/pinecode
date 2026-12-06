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

// RegisterForm mounts the form operations. Every handler goes through the
// dispatcher, so an operation that is not implemented yet still answers with
// a valid, empty body instead of a 404 the UI cannot render.
func RegisterForm(api huma.API, h Handler) {
	huma.Register(api, FormListOp, wrap[FormListRequest, FormListResponse]("form.list", h))
}

// FormListRequest is the request for GET /api/form.
type FormListRequest struct {
	LocationDirectory string `query:"location[directory]"`
}

// FormListResponse is the 200 response for form.list.
type FormListResponse struct {
	Body FormListResponseBody
}

var FormListOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/form",
	OperationID: "form.list",
	Summary:     "List pending forms",
	Tags:        []string{"form"},
}
