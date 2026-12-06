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

// RegisterMcp mounts the mcp operations. Every handler goes through the
// dispatcher, so an operation that is not implemented yet still answers with
// a valid, empty body instead of a 404 the UI cannot render.
func RegisterMcp(api huma.API, h Handler) {
	huma.Register(api, ExperimentalMcpConnectOp, wrap[ExperimentalMcpConnectRequest, ExperimentalMcpConnectResponse]("experimental.mcp.connect", h))
	huma.Register(api, ExperimentalMcpDisconnectOp, wrap[ExperimentalMcpDisconnectRequest, ExperimentalMcpDisconnectResponse]("experimental.mcp.disconnect", h))
	huma.Register(api, McpListOp, wrap[McpListRequest, McpListResponse]("mcp.list", h))
	huma.Register(api, McpResourceCatalogOp, wrap[McpResourceCatalogRequest, McpResourceCatalogResponse]("mcp.resource.catalog", h))
	huma.Register(api, McpServerGetOp, wrap[McpServerGetRequest, McpServerGetResponse]("mcp.server.get", h))
	huma.Register(api, McpServerSetOp, wrap[McpServerSetRequest, McpServerSetResponse]("mcp.server.set", h))
	huma.Register(api, McpServerRemoveOp, wrap[McpServerRemoveRequest, McpServerRemoveResponse]("mcp.server.remove", h))
}

// ExperimentalMcpConnectRequest is the request for POST /api/experimental/mcp/{server}/connect.
type ExperimentalMcpConnectRequest struct {
	Server            string `path:"server" required:"true"`
	LocationDirectory string `query:"location[directory]"`
}

// ExperimentalMcpConnectResponse is the empty experimental.mcp.connect response.
type ExperimentalMcpConnectResponse struct{}

var ExperimentalMcpConnectOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/experimental/mcp/{server}/connect",
	OperationID: "experimental.mcp.connect",
	Summary:     "Connect MCP server",
	Tags:        []string{"mcp"},
}

// ExperimentalMcpDisconnectRequest is the request for POST /api/experimental/mcp/{server}/disconnect.
type ExperimentalMcpDisconnectRequest struct {
	Server            string `path:"server" required:"true"`
	LocationDirectory string `query:"location[directory]"`
}

// ExperimentalMcpDisconnectResponse is the empty experimental.mcp.disconnect response.
type ExperimentalMcpDisconnectResponse struct{}

var ExperimentalMcpDisconnectOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/experimental/mcp/{server}/disconnect",
	OperationID: "experimental.mcp.disconnect",
	Summary:     "Disconnect MCP server",
	Tags:        []string{"mcp"},
}

// McpListRequest is the request for GET /api/mcp.
type McpListRequest struct {
	LocationDirectory string `query:"location[directory]"`
}

// McpListResponse is the 200 response for mcp.list.
type McpListResponse struct {
	Body McpListResponseBody
}

var McpListOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/mcp",
	OperationID: "mcp.list",
	Summary:     "List MCP servers",
	Tags:        []string{"mcp"},
}

// McpResourceCatalogRequest is the request for GET /api/mcp/resource.
type McpResourceCatalogRequest struct {
	LocationDirectory string `query:"location[directory]"`
}

// McpResourceCatalogResponse is the 200 response for mcp.resource.catalog.
type McpResourceCatalogResponse struct {
	Body McpResourceCatalogResponseBody
}

var McpResourceCatalogOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/mcp/resource",
	OperationID: "mcp.resource.catalog",
	Summary:     "List MCP resources",
	Tags:        []string{"mcp"},
}

// McpServerGetRequest is the request for GET /api/mcp/server/{server}.
type McpServerGetRequest struct {
	Server            string `path:"server" required:"true"`
	LocationDirectory string `query:"location[directory]"`
}

// McpServerGetResponse is the 200 response for mcp.server.get.
type McpServerGetResponse struct {
	Body McpServerDetailResponseBody
}

var McpServerGetOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/mcp/server/{server}",
	OperationID: "mcp.server.get",
	Summary:     "Read one MCP server",
	Tags:        []string{"mcp"},
}

// McpServerSetRequest is the request for PUT /api/mcp/server/{server}.
//
// Scope is a query parameter rather than a body field because it decides which
// file is written, and a request that cannot name its file must not be able to
// guess one. Fingerprint is the fingerprint the editor read; the server refuses a
// write whose basis is no longer on disk.
type McpServerSetRequest struct {
	Server            string   `path:"server" required:"true"`
	Scope             McpScope `query:"scope" required:"true" enum:"project,global"`
	Fingerprint       string   `query:"fingerprint"`
	LocationDirectory string   `query:"location[directory]"`
	Body              McpServerSetBody
}

// McpServerSetResponse is the 200 response for mcp.server.set.
type McpServerSetResponse struct {
	Body McpServerDetailResponseBody
}

var McpServerSetOp = huma.Operation{
	Method:      http.MethodPut,
	Path:        "/api/mcp/server/{server}",
	OperationID: "mcp.server.set",
	Summary:     "Create or replace an MCP server",
	Tags:        []string{"mcp"},
}

// McpServerRemoveRequest is the request for DELETE /api/mcp/server/{server}.
type McpServerRemoveRequest struct {
	Server            string   `path:"server" required:"true"`
	Scope             McpScope `query:"scope" required:"true" enum:"project,global"`
	LocationDirectory string   `query:"location[directory]"`
}

// McpServerRemoveResponse is the empty mcp.server.remove response. huma answers it
// with 204, which is what a delete with nothing to report should be.
type McpServerRemoveResponse struct{}

var McpServerRemoveOp = huma.Operation{
	Method:      http.MethodDelete,
	Path:        "/api/mcp/server/{server}",
	OperationID: "mcp.server.remove",
	Summary:     "Delete an MCP server",
	Tags:        []string{"mcp"},
}
