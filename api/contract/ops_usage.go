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

// RegisterUsage mounts the usage operations. Every handler goes through the
// dispatcher, so an operation that is not implemented yet still answers with
// a valid, empty body instead of a 404 the UI cannot render.
func RegisterUsage(api huma.API, h Handler) {
	huma.Register(api, ExperimentalUsageLimitsOp, wrap[ExperimentalUsageLimitsRequest, ExperimentalUsageLimitsResponse]("experimental.usage.limits", h))
}

// ExperimentalUsageLimitsRequest is the request for GET /api/experimental/usage/limits.
type ExperimentalUsageLimitsRequest struct {
	LocationDirectory string `query:"location[directory]"`
}

// ExperimentalUsageLimitsResponse is the 200 response for experimental.usage.limits.
type ExperimentalUsageLimitsResponse struct {
	Body ExperimentalUsageLimitsResponseBody
}

var ExperimentalUsageLimitsOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/experimental/usage/limits",
	OperationID: "experimental.usage.limits",
	Summary:     "Get usage limits",
	Tags:        []string{"usage"},
}
