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

// RegisterLocation mounts the location operations. Every handler goes through the
// dispatcher, so an operation that is not implemented yet still answers with
// a valid, empty body instead of a 404 the UI cannot render.
func RegisterLocation(api huma.API, h Handler) {
	huma.Register(api, LocationGetOp, wrap[LocationGetRequest, LocationGetResponse]("location.get", h))
	huma.Register(api, LocationReloadOp, wrap[LocationReloadRequest, LocationReloadResponse]("location.reload", h))
}

// LocationGetRequest is the request for GET /api/location.
type LocationGetRequest struct {
	LocationDirectory string `query:"location[directory]"`
}

// LocationGetResponseBody is the 200 body of location.get.
type LocationGetResponseBody = LocationPublicInfo

// LocationGetResponse is the 200 response for location.get.
type LocationGetResponse struct {
	Body LocationGetResponseBody
}

var LocationGetOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/location",
	OperationID: "location.get",
	Summary:     "Get location",
	Tags:        []string{"location"},
}

// LocationReloadRequest is the request for POST /api/location/reload.
type LocationReloadRequest struct {
	_ struct{} `json:"-"`
}

// LocationReloadResponse is the empty location.reload response.
type LocationReloadResponse struct{}

var LocationReloadOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/location/reload",
	OperationID: "location.reload",
	Summary:     "Reload configuration",
	Tags:        []string{"location"},
}
