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

// RegisterModel mounts the model operations. Every handler goes through the
// dispatcher, so an operation that is not implemented yet still answers with
// a valid, empty body instead of a 404 the UI cannot render.
func RegisterModel(api huma.API, h Handler) {
	huma.Register(api, ModelListOp, wrap[ModelListRequest, ModelListResponse]("model.list", h))
	huma.Register(api, ModelConfigListOp, wrap[ModelConfigListRequest, ModelConfigListResponse]("model.config.list", h))
	huma.Register(api, ModelConfigUpdateOp, wrap[ModelConfigUpdateRequest, ModelConfigUpdateResponse]("model.config.update", h))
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

// ModelConfigListRequest is the request for GET /api/model/config.
type ModelConfigListRequest struct {
	LocationDirectory string `query:"location[directory]"`
}

// ModelConfigListResponse is the 200 response for model.config.list.
type ModelConfigListResponse struct {
	Body ModelConfigListResponseBody
}

var ModelConfigListOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/model/config",
	OperationID: "model.config.list",
	Summary:     "List model settings",
	Tags:        []string{"model"},
}

// ModelConfigUpdateRequest is the request for PATCH /api/model/config.
type ModelConfigUpdateRequest struct {
	Body ModelParams
}

// ModelConfigUpdateResponse is the empty model.config.update response.
type ModelConfigUpdateResponse struct{}

var ModelConfigUpdateOp = huma.Operation{
	Method:      http.MethodPatch,
	Path:        "/api/model/config",
	OperationID: "model.config.update",
	Summary:     "Update model settings",
	Tags:        []string{"model"},
}
