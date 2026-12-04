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

// RegisterWebsearch mounts the websearch operations. Every handler goes through the
// dispatcher, so an operation that is not implemented yet still answers with
// a valid, empty body instead of a 404 the UI cannot render.
func RegisterWebsearch(api huma.API, h Handler) {
	huma.Register(api, WebsearchProvidersOp, wrap[WebsearchProvidersRequest, WebsearchProvidersResponse]("websearch.providers", h))
}

// WebsearchProvidersRequest is the request for GET /api/websearch/provider.
type WebsearchProvidersRequest struct {
	LocationDirectory string `query:"location[directory]"`
}

// WebsearchProvidersResponse is the 200 response for websearch.providers.
type WebsearchProvidersResponse struct {
	Body WebsearchProvidersResponseBody
}

var WebsearchProvidersOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/websearch/provider",
	OperationID: "websearch.providers",
	Summary:     "List web search providers",
	Tags:        []string{"websearch"},
}
