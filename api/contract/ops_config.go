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

// RegisterConfig mounts the config operations. Every handler goes through the
// dispatcher, so an operation that is not implemented yet still answers with
// a valid, empty body instead of a 404 the UI cannot render.
func RegisterConfig(api huma.API, h Handler) {
	registerPrompts(api, h)
	huma.Register(api, ConfigGetOp, wrap[ConfigGetRequest, ConfigGetResponse]("config.get", h))
	huma.Register(api, ConfigShellsOp, wrap[ConfigShellsRequest, ConfigShellsResponse]("config.shells", h))
	huma.Register(api, ConfigShellTestOp, wrap[ConfigShellTestRequest, ConfigShellTestResponse]("config.shell.test", h))
	huma.Register(api, ConfigBrowsersOp, wrap[ConfigBrowsersRequest, ConfigBrowsersResponse]("config.browsers", h))
	huma.Register(api, ConfigEgressGetOp, wrap[ConfigEgressGetRequest, ConfigEgressGetResponse]("config.egress.get", h))
	huma.Register(api, ConfigEgressUpdateOp, wrap[ConfigEgressUpdateRequest, ConfigEgressUpdateResponse]("config.egress.update", h))
	huma.Register(api, ConfigLogsExportOp, wrap[ConfigLogsExportRequest, FsReadResponse]("config.logs.export", h))
	huma.Register(api, ExperimentalConfigUpdateOp, wrap[ExperimentalConfigUpdateRequest, ExperimentalConfigUpdateResponse]("experimental.config.update", h))
}

// ConfigGetRequest is the request for GET /api/config.
type ConfigGetRequest struct {
	LocationDirectory string `query:"location[directory]"`
}

// ConfigGetResponseBody is the 200 body of config.get.
type ConfigGetResponseBody = []ConfigEntry

// ConfigGetResponse is the 200 response for config.get.
type ConfigGetResponse struct {
	Body ConfigGetResponseBody
}

var ConfigGetOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/config",
	OperationID: "config.get",
	Summary:     "Get configuration",
	Tags:        []string{"config"},
}

// ConfigShellsRequest is the request for GET /api/config/shell.
type ConfigShellsRequest struct {
	_ struct{} `json:"-"`
}

// ConfigShellsResponseBody is the 200 body of config.shells.
type ConfigShellsResponseBody = []ConfigShellOption

// ConfigShellsResponse is the 200 response for config.shells.
type ConfigShellsResponse struct {
	Body ConfigShellsResponseBody
}

var ConfigShellsOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/config/shell",
	OperationID: "config.shells",
	Summary:     "List available shells",
	Tags:        []string{"config"},
}

// ConfigShellTestRequest is the request for POST /api/config/shell/test.
type ConfigShellTestRequest struct {
	Body ConfigShellTestRequestBody
}

// ConfigShellTestResponse is the 200 response for config.shell.test.
type ConfigShellTestResponse struct {
	Body ConfigShellTestResult
}

var ConfigShellTestOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/config/shell/test",
	OperationID: "config.shell.test",
	Summary:     "Run basic and PTY self-tests against the configured or specified shell",
	Tags:        []string{"config"},
}

// ConfigBrowsersRequest is the request for GET /api/config/browsers.
type ConfigBrowsersRequest struct {
	_ struct{} `json:"-"`
}

// ConfigBrowsersResponseBody is the 200 body of config.browsers.
type ConfigBrowsersResponseBody = []ConfigBrowserOption

// ConfigBrowsersResponse is the 200 response for config.browsers.
type ConfigBrowsersResponse struct {
	Body ConfigBrowsersResponseBody
}

var ConfigBrowsersOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/config/browsers",
	OperationID: "config.browsers",
	Summary:     "List detected Chromium-family browsers for desktop mode",
	Tags:        []string{"config"},
}

// ConfigEgressGetRequest is the request for GET /api/config/egress.
type ConfigEgressGetRequest struct {
	_ struct{} `json:"-"`
}

// ConfigEgressGetResponse is the 200 response for config.egress.get.
type ConfigEgressGetResponse struct {
	Body ConfigEgressState
}

var ConfigEgressGetOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/config/egress",
	OperationID: "config.egress.get",
	Summary:     "Get loopback egress proxy and credential broker configuration",
	Tags:        []string{"config"},
}

// ConfigEgressUpdateRequest is the request for PATCH /api/config/egress.
type ConfigEgressUpdateRequest struct {
	Body ConfigEgressUpdateBody
}

// ConfigEgressUpdateResponse is the 200 response for config.egress.update.
type ConfigEgressUpdateResponse struct {
	Body ConfigEgressState
}

var ConfigEgressUpdateOp = huma.Operation{
	Method:      http.MethodPatch,
	Path:        "/api/config/egress",
	OperationID: "config.egress.update",
	Summary:     "Update loopback egress proxy and credential broker configuration",
	Tags:        []string{"config"},
}

// ConfigLogsExportRequest is the request for GET /api/config/logs/export.
type ConfigLogsExportRequest struct {
	_ struct{} `json:"-"`
}

var ConfigLogsExportOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/config/logs/export",
	Responses:   fileResponses(),
	OperationID: "config.logs.export",
	Summary:     "Download recent runtime logs as a ZIP archive",
	Tags:        []string{"config"},
}

// ExperimentalConfigUpdateRequest is the request for PATCH /api/experimental/config.
type ExperimentalConfigUpdateRequest struct {
	Body ConfigPatch
}

// ExperimentalConfigUpdateResponse is the empty experimental.config.update response.
type ExperimentalConfigUpdateResponse struct{}

var ExperimentalConfigUpdateOp = huma.Operation{
	Method:      http.MethodPatch,
	Path:        "/api/experimental/config",
	OperationID: "experimental.config.update",
	Summary:     "Update global configuration",
	Tags:        []string{"config"},
}
