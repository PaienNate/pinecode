// The lightweight LSP status and toggle contract. Like every ops file here,
// these shapes are the authority the TypeScript client is generated from.

package contract

import (
	"net/http"

	"github.com/danielgtaylor/huma/v2"
)

// RegisterLsp mounts the language server operations.
func RegisterLsp(api huma.API, h Handler) {
	huma.Register(api, LspListOp, wrap[LspListRequest, LspListResponse]("lsp.list", h))
	huma.Register(api, LspEnableOp, wrap[LspToggleRequest, LspToggleResponse]("lsp.enable", h))
	huma.Register(api, LspDisableOp, wrap[LspToggleRequest, LspToggleResponse]("lsp.disable", h))
}

// LspServerInfo describes one built-in language server and its live state.
type LspServerInfo struct {
	ID           string   `json:"id"`
	Command      string   `json:"command"`
	ResolvedPath string   `json:"resolvedPath,omitempty"`
	Extensions   []string `json:"extensions"`
	Enabled      bool     `json:"enabled"`
	Available    bool     `json:"available"`
	Running      bool     `json:"running"`
	ActiveCount  int      `json:"activeCount"`
	Status       string   `json:"status" enum:"running,ready,missing,disabled"`
}

// LspListResponseBody is the 200 body of lsp.list.
type LspListResponseBody struct {
	Data []LspServerInfo `json:"data"`
}

// LspListRequest is the request for GET /api/lsp.
type LspListRequest struct {
	LocationDirectory string `query:"location[directory]"`
}

// LspListResponse is the 200 response for lsp.list.
type LspListResponse struct {
	Body LspListResponseBody
}

var LspListOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/lsp",
	OperationID: "lsp.list",
	Summary:     "List built-in language servers and their status",
	Tags:        []string{"lsp"},
}

// LspToggleRequest is the request for POST /api/lsp/{id}/enable and /disable.
type LspToggleRequest struct {
	ID string `path:"id" required:"true"`
}

// LspToggleResponse is the empty response for lsp.enable / lsp.disable.
type LspToggleResponse struct{}

var LspEnableOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/lsp/{id}/enable",
	OperationID: "lsp.enable",
	Summary:     "Enable a built-in language server",
	Tags:        []string{"lsp"},
}

var LspDisableOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/lsp/{id}/disable",
	OperationID: "lsp.disable",
	Summary:     "Disable a built-in language server",
	Tags:        []string{"lsp"},
}
