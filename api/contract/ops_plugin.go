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

// RegisterPlugin mounts the plugin operations. Every handler goes through the
// dispatcher, so an operation that is not implemented yet still answers with
// a valid, empty body instead of a 404 the UI cannot render.
func RegisterPlugin(api huma.API, h Handler) {
	huma.Register(api, PluginCheckOp, wrap[PluginCheckRequest, PluginCheckResponse]("plugin.check", h))
	huma.Register(api, PluginListOp, wrap[PluginListRequest, PluginListResponse]("plugin.list", h))
	huma.Register(api, PluginUpdateOp, wrap[PluginUpdateRequest, PluginUpdateResponse]("plugin.update", h))
}

// PluginCheckRequestBody is the request body of plugin.check.
type PluginCheckRequestBody struct {
	Target *string `json:"target,omitempty"`
}

// PluginCheckRequest is the request for POST /api/plugin/check.
type PluginCheckRequest struct {
	LocationDirectory string `query:"location[directory]"`
	Body              PluginCheckRequestBody
}

// PluginCheckResponse is the 200 response for plugin.check.
type PluginCheckResponse struct {
	Body PluginCheckResponseBody
}

var PluginCheckOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/plugin/check",
	OperationID: "plugin.check",
	Summary:     "Check plugin updates",
	Tags:        []string{"plugin"},
}

// PluginListRequest is the request for GET /api/plugin.
type PluginListRequest struct {
	LocationDirectory string `query:"location[directory]"`
}

// PluginListResponse is the 200 response for plugin.list.
type PluginListResponse struct {
	Body PluginListResponseBody
}

var PluginListOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/plugin",
	OperationID: "plugin.list",
	Summary:     "List plugins",
	Tags:        []string{"plugin"},
}

// PluginUpdateRequestBody is the request body of plugin.update.
type PluginUpdateRequestBody struct {
	Targets []string `json:"targets"`
}

// PluginUpdateRequest is the request for POST /api/plugin/update.
type PluginUpdateRequest struct {
	LocationDirectory string `query:"location[directory]"`
	Body              PluginUpdateRequestBody
}

// PluginUpdateResponse is the empty plugin.update response.
type PluginUpdateResponse struct{}

var PluginUpdateOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/plugin/update",
	OperationID: "plugin.update",
	Summary:     "Update plugins",
	Tags:        []string{"plugin"},
}
