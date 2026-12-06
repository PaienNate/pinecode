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

// RegisterFlag mounts the flag operations. Every handler goes through the
// dispatcher, so an operation that is not implemented yet still answers with
// a valid, empty body instead of a 404 the UI cannot render.
func RegisterFlag(api huma.API, h Handler) {
	huma.Register(api, ExperimentalFlagGetOp, wrap[ExperimentalFlagGetRequest, ExperimentalFlagGetResponse]("experimental.flag.get", h))
}

// ExperimentalFlagGetRequest is the request for GET /api/experimental/flag.
type ExperimentalFlagGetRequest struct {
	LocationDirectory string `query:"location[directory]"`
}

// ExperimentalFlagGetResponse is the 200 response for experimental.flag.get.
type ExperimentalFlagGetResponse struct {
	Body ExperimentalFlagGetResponseBody
}

var ExperimentalFlagGetOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/experimental/flag",
	OperationID: "experimental.flag.get",
	Summary:     "Get feature flags",
	Tags:        []string{"flag"},
}
