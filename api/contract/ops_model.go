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

// RegisterModel mounts the model operations. Every handler goes through the
// dispatcher, so an operation that is not implemented yet still answers with
// a valid, empty body instead of a 404 the UI cannot render.
func RegisterModel(api huma.API, h Handler) {
	huma.Register(api, ModelListOp, wrap[ModelListRequest, ModelListResponse]("model.list", h))
	huma.Register(api, ModelConfigListOp, wrap[ModelConfigListRequest, ModelConfigListResponse]("model.config.list", h))
	huma.Register(api, ModelConfigUpdateOp, wrap[ModelConfigUpdateRequest, ModelConfigUpdateResponse]("model.config.update", h))
	huma.Register(api, ModelCatalogGetOp, wrap[struct{}, ModelCatalogStatusResponse]("model.catalog.get", h))
	huma.Register(api, ModelCatalogConfigUpdateOp, wrap[ModelCatalogConfigUpdateRequest, ModelCatalogStatusResponse]("model.catalog.config.update", h))
	huma.Register(api, ModelCatalogSyncOp, wrap[struct{}, ModelCatalogStatusResponse]("model.catalog.sync", h))
	huma.Register(api, ModelCatalogExportOp, wrap[struct{}, ModelCatalogExportResponse]("model.catalog.export", h))
	huma.Register(api, ModelCatalogImportOp, wrap[ModelCatalogImportRequest, ModelCatalogStatusResponse]("model.catalog.import", h))
	huma.Register(api, ModelCatalogResetOp, wrap[struct{}, ModelCatalogStatusResponse]("model.catalog.reset", h))
	huma.Register(api, ModelBenchmarksListOp, wrap[struct{}, ModelBenchmarksListResponse]("model.benchmarks.list", h))
}

// ModelListRequest is the request for GET /api/model.
type ModelListRequest struct {
	LocationDirectory string   `query:"location[directory]"`
	Types             []string `query:"types"`
}

// ModelListResponse is the 200 response for model.list.
type ModelListResponse struct {
	Body ModelListResponseBody
}

var ModelListOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/model",
	OperationID: "model.list",
	Summary:     "List models",
	Tags:        []string{"model"},
}

// ModelConfigListRequest is the request for GET /api/model/config.
type ModelConfigListRequest struct {
	LocationDirectory string `query:"location[directory]"`
}

// ModelConfigListResponse is the 200 response for model.config.list.
type ModelConfigListResponse struct {
	Body ModelConfigListResponseBody
}

var ModelConfigListOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/model/config",
	OperationID: "model.config.list",
	Summary:     "List model settings",
	Tags:        []string{"model"},
}

// ModelConfigUpdateRequest is the request for PATCH /api/model/config.
type ModelConfigUpdateRequest struct {
	Body ModelParams
}

// ModelConfigUpdateResponse is the empty model.config.update response.
type ModelConfigUpdateResponse struct{}

var ModelConfigUpdateOp = huma.Operation{
	Method:      http.MethodPatch,
	Path:        "/api/model/config",
	OperationID: "model.config.update",
	Summary:     "Update model settings",
	Tags:        []string{"model"},
}

// ModelCatalogStatus reports the active model specification catalog status
// (models.dev auto-sync toggle, cache source, model counts, and last error).
type ModelCatalogStatus struct {
	AutoSync             bool   `json:"auto_sync"`
	SourceURL            string `json:"source_url"`
	Source               string `json:"source" enum:"embedded,models.dev,imported"`
	ModelCount           int64  `json:"model_count"`
	EmbeddedCount        int64  `json:"embedded_count"`
	OverrideCount        int64  `json:"override_count"`
	DefaultContextWindow int64  `json:"default_context_window"`
	UpdatedAt            int64  `json:"updated_at,omitempty"`
	Syncing              bool   `json:"syncing"`
	LastError            string `json:"last_error,omitempty"`
}

// ModelCatalogStatusResponse is the 200 response for model.catalog.* status operations.
type ModelCatalogStatusResponse struct {
	Body ModelCatalogStatus
}

// ModelCatalogConfigUpdateRequest updates auto-sync and/or source URL settings.
type ModelCatalogConfigUpdateRequest struct {
	Body struct {
		AutoSync  *bool   `json:"auto_sync,omitempty"`
		SourceURL *string `json:"source_url,omitempty" maxLength:"2048"`
	}
}

// ModelCatalogExportPrice is one model's USD/1M-token pricing in an exported catalog.
type ModelCatalogExportPrice struct {
	Input  float64  `json:"input"`
	Output float64  `json:"output"`
	Cached *float64 `json:"cached,omitempty"`
}

// ModelCatalogExportEntry is one model entry in an exported catalog JSON.
type ModelCatalogExportEntry struct {
	ContextWindow int                      `json:"context_window"`
	MaxTokens     int                      `json:"max_tokens,omitempty"`
	Multimodal    bool                     `json:"multimodal,omitempty"`
	Price         *ModelCatalogExportPrice `json:"price,omitempty"`
}

// ModelCatalogExportBody is the portable JSON document returned by model.catalog.export.
type ModelCatalogExportBody struct {
	Version   int                                `json:"version"`
	Source    string                             `json:"source"`
	UpdatedAt int64                              `json:"updated_at,omitempty"`
	Models    map[string]ModelCatalogExportEntry `json:"models"`
}

// ModelCatalogExportResponse is the 200 response for model.catalog.export.
type ModelCatalogExportResponse struct {
	Body ModelCatalogExportBody
}

// ModelCatalogImportRequest imports a JSON model catalog (PineCode export,
// raw models.dev/api.json, or compact models.json).
type ModelCatalogImportRequest struct {
	Body struct {
		Raw  string `json:"raw" minLength:"2"`
		Mode string `json:"mode,omitempty" enum:"merge,replace"`
	}
}

var ModelCatalogGetOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/model/catalog",
	OperationID: "model.catalog.get",
	Summary:     "Read model catalog status",
	Tags:        []string{"model"},
}

var ModelCatalogConfigUpdateOp = huma.Operation{
	Method:      http.MethodPatch,
	Path:        "/api/model/catalog/config",
	OperationID: "model.catalog.config.update",
	Summary:     "Update model catalog sync settings",
	Tags:        []string{"model"},
}

var ModelCatalogSyncOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/model/catalog/sync",
	OperationID: "model.catalog.sync",
	Summary:     "Sync model catalog from models.dev",
	Tags:        []string{"model"},
}

var ModelCatalogExportOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/model/catalog/export",
	OperationID: "model.catalog.export",
	Summary:     "Export merged model catalog JSON",
	Tags:        []string{"model"},
}

var ModelCatalogImportOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/model/catalog/import",
	OperationID: "model.catalog.import",
	Summary:     "Import model catalog JSON",
	Tags:        []string{"model"},
}

var ModelCatalogResetOp = huma.Operation{
	Method:      http.MethodDelete,
	Path:        "/api/model/catalog/cache",
	OperationID: "model.catalog.reset",
	Summary:     "Reset model catalog to embedded baseline",
	Tags:        []string{"model"},
}

// ModelBenchmarkLeaderboardEntry is one global model entry on the unified leaderboard.
type ModelBenchmarkLeaderboardEntry struct {
	Rank         int      `json:"rank"`
	Key          string   `json:"key"`
	Name         string   `json:"name"`
	Intelligence *float64 `json:"intelligence,omitempty"`
	Coding       *float64 `json:"coding,omitempty"`
	Summary      *string  `json:"summary,omitempty"`
	Source       *string  `json:"source,omitempty"`
}

// ModelBenchmarksListBody is the 200 body for model.benchmarks.list.
type ModelBenchmarksListBody struct {
	UpdatedAt int64                            `json:"updated_at,omitempty"`
	Data      []ModelBenchmarkLeaderboardEntry `json:"data"`
}

// ModelBenchmarksListResponse is the 200 response for model.benchmarks.list.
type ModelBenchmarksListResponse struct {
	Body ModelBenchmarksListBody
}

var ModelBenchmarksListOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/model/benchmarks",
	OperationID: "model.benchmarks.list",
	Summary:     "List global model intelligence leaderboard",
	Tags:        []string{"model"},
}
