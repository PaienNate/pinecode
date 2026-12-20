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

// RegisterWebsearch mounts the websearch operations. Every handler goes through the
// dispatcher, so an operation that is not implemented yet still answers with
// a valid, empty body instead of a 404 the UI cannot render.
func RegisterWebsearch(api huma.API, h Handler) {
	huma.Register(api, WebsearchProvidersOp, wrap[WebsearchProvidersRequest, WebsearchProvidersResponse]("websearch.providers", h))
	huma.Register(api, huma.Operation{Method: http.MethodGet, Path: "/api/websearch/settings", OperationID: "websearch.settings.get", Summary: "Read web search settings", Tags: []string{"websearch"}}, wrap[struct{}, WebSearchSettingsResponse]("websearch.settings.get", h))
	huma.Register(api, huma.Operation{Method: http.MethodPatch, Path: "/api/websearch/settings", OperationID: "websearch.settings.update", Summary: "Update web search settings", Tags: []string{"websearch"}}, wrap[WebSearchUpdateRequest, WebSearchSettingsResponse]("websearch.settings.update", h))
	huma.Register(api, huma.Operation{Method: http.MethodPost, Path: "/api/websearch/test", OperationID: "websearch.test", Summary: "Test web search engines without using cached responses", Tags: []string{"websearch"}}, wrap[WebSearchTestRequest, WebSearchTestResponse]("websearch.test", h))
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

type WebSearchSettings struct {
	Enabled            bool            `json:"enabled"`
	Engines            []string        `json:"engines"`
	Available          []string        `json:"available"`
	KeyConfigured      map[string]bool `json:"keyConfigured"`
	SearXNGURL         string          `json:"searxngURL"`
	EngineTimeout      int             `json:"engineTimeout"`
	TotalTimeout       int             `json:"totalTimeout"`
	MaxConcurrent      int             `json:"maxConcurrent"`
	WebFetchValidateIP bool            `json:"webfetchValidateIP"`
}

type WebSearchSettingsResponse struct{ Body WebSearchSettings }

type WebSearchUpdateRequest struct {
	Body struct {
		Enabled            *bool             `json:"enabled,omitempty"`
		Engines            *[]string         `json:"engines,omitempty"`
		Keys               map[string]string `json:"keys,omitempty"`
		SearXNGURL         *string           `json:"searxngURL,omitempty" maxLength:"2048"`
		EngineTimeout      *int              `json:"engineTimeout,omitempty" minimum:"1" maximum:"60"`
		TotalTimeout       *int              `json:"totalTimeout,omitempty" minimum:"1" maximum:"120"`
		MaxConcurrent      *int              `json:"maxConcurrent,omitempty" minimum:"1" maximum:"11"`
		WebFetchValidateIP *bool             `json:"webfetchValidateIP,omitempty"`
	}
}

type WebSearchTestRequest struct {
	Body struct {
		Engine string `json:"engine,omitempty"`
	}
}

type WebSearchTestReport struct {
	Engine  string `json:"engine"`
	Status  string `json:"status" enum:"ok,empty,blocked,error"`
	Results int    `json:"results"`
	Reason  string `json:"reason,omitempty"`
	TookMS  int64  `json:"tookMs"`
}

type WebSearchTestResponse struct{ Body []WebSearchTestReport }
