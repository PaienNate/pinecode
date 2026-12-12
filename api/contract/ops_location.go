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
	huma.Register(api, LocationRevealOp, wrap[LocationRevealRequest, LocationRevealResponse]("location.reveal", h))
	huma.Register(api, LocationOpenPathOp, wrap[LocationOpenPathRequest, LocationOpenPathResponse]("location.openPath", h))
	huma.Register(api, LocationOpenEditorOp, wrap[LocationOpenEditorRequest, LocationOpenEditorResponse]("location.openEditor", h))
	huma.Register(api, LocationPickDirectoryOp, wrap[LocationPickDirectoryRequest, LocationPickDirectoryResponse]("location.pickDirectory", h))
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

// LocationRevealRequestBody is the JSON body for POST /api/location/reveal.
type LocationRevealRequestBody struct {
	Path string `json:"path"`
}

// LocationRevealRequest is the request for POST /api/location/reveal.
type LocationRevealRequest struct {
	Body LocationRevealRequestBody
}

// LocationRevealResponseBody is the 200 body of location.reveal.
type LocationRevealResponseBody struct {
	Revealed bool `json:"revealed"`
}

// LocationRevealResponse is the 200 response for location.reveal.
type LocationRevealResponse struct {
	Body LocationRevealResponseBody
}

var LocationRevealOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/location/reveal",
	OperationID: "location.reveal",
	Summary:     "Reveal a local file or folder in the host file manager (loopback only)",
	Tags:        []string{"location"},
}

// LocationOpenPathRequestBody is the JSON body for POST /api/location/open-path.
type LocationOpenPathRequestBody struct {
	App  string `json:"app,omitempty"`
	Path string `json:"path"`
}

// LocationOpenPathRequest is the request for POST /api/location/open-path.
type LocationOpenPathRequest struct {
	Body LocationOpenPathRequestBody
}

// LocationOpenPathResponse is the empty 200 response for location.openPath.
type LocationOpenPathResponse struct{}

var LocationOpenPathOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/location/open-path",
	OperationID: "location.openPath",
	Summary:     "Open a local file or directory in an external app (loopback only)",
	Tags:        []string{"location"},
}

// LocationOpenEditorRequestBody is the JSON body for POST /api/location/open-editor.
type LocationOpenEditorRequestBody struct {
	Editor        string `json:"editor,omitempty"`
	CustomCommand string `json:"customCommand,omitempty"`
	Path          string `json:"path"`
}

// LocationOpenEditorRequest is the request for POST /api/location/open-editor.
type LocationOpenEditorRequest struct {
	Body LocationOpenEditorRequestBody
}

// LocationOpenEditorResponseBody is the 200 body of location.openEditor.
type LocationOpenEditorResponseBody struct {
	Opened bool `json:"opened"`
}

// LocationOpenEditorResponse is the 200 response for location.openEditor.
type LocationOpenEditorResponse struct {
	Body LocationOpenEditorResponseBody
}

var LocationOpenEditorOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/location/open-editor",
	OperationID: "location.openEditor",
	Summary:     "Open a local file or workspace directory in a detected or custom IDE (loopback only)",
	Tags:        []string{"location"},
}

// LocationPickDirectoryRequestBody is the JSON body for POST /api/location/pick-directory.
type LocationPickDirectoryRequestBody struct {
	Title string `json:"title,omitempty"`
}

// LocationPickDirectoryRequest is the request for POST /api/location/pick-directory.
type LocationPickDirectoryRequest struct {
	Body LocationPickDirectoryRequestBody
}

// LocationPickDirectoryResponseBody is the 200 body of location.pickDirectory.
type LocationPickDirectoryResponseBody struct {
	Cancelled   bool   `json:"cancelled"`
	Path        string `json:"path,omitempty"`
	Unavailable bool   `json:"unavailable"`
}

// LocationPickDirectoryResponse is the 200 response for location.pickDirectory.
type LocationPickDirectoryResponse struct {
	Body LocationPickDirectoryResponseBody
}

var LocationPickDirectoryOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/location/pick-directory",
	OperationID: "location.pickDirectory",
	Summary:     "Open the host OS native directory picker dialog (loopback only)",
	Tags:        []string{"location"},
}
