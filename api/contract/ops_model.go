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

// RegisterModel mounts the model operations. Every handler goes through the
// dispatcher, so an operation that is not implemented yet still answers with
// a valid, empty body instead of a 404 the UI cannot render.
func RegisterModel(api huma.API, h Handler) {
	huma.Register(api, ModelListOp, wrap[ModelListRequest, ModelListResponse]("model.list", h))
}

// ModelListRequest is the request for GET /api/model.
type ModelListRequest struct {
	LocationDirectory string   `query:"location[directory]"`
	Types             []string `query:"types"`
}

// ModelListResponse is the 200 response for model.list.
type ModelListResponse struct {
	Body ModelListResponseBody
}

var ModelListOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/model",
	OperationID: "model.list",
	Summary:     "List models",
	Tags:        []string{"model"},
}
