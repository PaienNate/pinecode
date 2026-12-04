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

// RegisterMcp mounts the mcp operations. Every handler goes through the
// dispatcher, so an operation that is not implemented yet still answers with
// a valid, empty body instead of a 404 the UI cannot render.
func RegisterMcp(api huma.API, h Handler) {
	huma.Register(api, ExperimentalMcpConnectOp, wrap[ExperimentalMcpConnectRequest, ExperimentalMcpConnectResponse]("experimental.mcp.connect", h))
	huma.Register(api, ExperimentalMcpDisconnectOp, wrap[ExperimentalMcpDisconnectRequest, ExperimentalMcpDisconnectResponse]("experimental.mcp.disconnect", h))
	huma.Register(api, McpListOp, wrap[McpListRequest, McpListResponse]("mcp.list", h))
	huma.Register(api, McpResourceCatalogOp, wrap[McpResourceCatalogRequest, McpResourceCatalogResponse]("mcp.resource.catalog", h))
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
