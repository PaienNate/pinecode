// Global conversation search contract.
//
// Like every ops file in this package, these Go types are the single source of
// truth used to generate ui/openapi.huma.json and the TypeScript client.

package contract

import (
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"auth/internal/host/search"
)

// RegisterSearch mounts the global conversation search and index management operations.
func RegisterSearch(api huma.API, h Handler) {
	huma.Register(api, huma.Operation{
		Method:      http.MethodGet,
		Path:        "/api/search/status",
		OperationID: "search.status",
		Summary:     "Read global conversation search status and statistics",
		Tags:        []string{"search"},
	}, wrap[struct{}, SearchStatusResponse]("search.status", h))

	huma.Register(api, huma.Operation{
		Method:      http.MethodPatch,
		Path:        "/api/search/settings",
		OperationID: "search.settings.update",
		Summary:     "Enable or disable global conversation search",
		Tags:        []string{"search"},
	}, wrap[SearchSettingsUpdateRequest, SearchStatusResponse]("search.settings.update", h))

	huma.Register(api, huma.Operation{
		Method:      http.MethodPost,
		Path:        "/api/search/rebuild",
		OperationID: "search.rebuild",
		Summary:     "Rebuild the global conversation search index from scratch",
		Tags:        []string{"search"},
	}, wrap[struct{}, SearchStatusResponse]("search.rebuild", h))

	huma.Register(api, huma.Operation{
		Method:      http.MethodDelete,
		Path:        "/api/search/index",
		OperationID: "search.index.clear",
		Summary:     "Disable global search and delete all index data on disk",
		Tags:        []string{"search"},
	}, wrap[struct{}, SearchStatusResponse]("search.index.clear", h))

	huma.Register(api, huma.Operation{
		Method:      http.MethodGet,
		Path:        "/api/search/messages",
		OperationID: "search.messages",
		Summary:     "Search conversation titles and user/assistant messages",
		Tags:        []string{"search"},
	}, wrap[SearchMessagesRequest, SearchMessagesResponse]("search.messages", h))
}

// SearchStatusResponse wraps the full search status, progress and statistics payload.
type SearchStatusResponse struct {
	Body search.Status
}

// SearchSettingsUpdateRequest toggles global conversation search on or off.
type SearchSettingsUpdateRequest struct {
	Body struct {
		Enabled *bool `json:"enabled,omitempty"`
	}
}

// SearchMessagesRequest queries indexed conversations and replies.
type SearchMessagesRequest struct {
	Query     string `query:"q"`
	Role      string `query:"role" enum:"all,user,assistant"`
	ProjectID string `query:"projectID"`
	From      string `query:"from"`
	To        string `query:"to"`
	Sort      string `query:"sort" enum:"relevance,newest"`
	GroupBy   string `query:"groupBy" enum:"session,message"`
	Limit     int    `query:"limit" minimum:"1" maximum:"100"`
	Offset    int    `query:"offset" minimum:"0"`
}

// SearchMessagesResponse wraps matched sessions / messages with highlight segments.
type SearchMessagesResponse struct {
	Body search.QueryResponse
}
