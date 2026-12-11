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

// RegisterProvider mounts the provider operations. Every handler goes through the
// dispatcher, so an operation that is not implemented yet still answers with
// a valid, empty body instead of a 404 the UI cannot render.
func RegisterProvider(api huma.API, h Handler) {
	registerProviderBalance(api, h)
	registerProviderAuth(api, h)
	huma.Register(api, ProviderCreateOp, wrap[ProviderCreateRequest, ProviderCreateResponse]("provider.create", h))
	huma.Register(api, ProviderListOp, wrap[ProviderListRequest, ProviderListResponse]("provider.list", h))
	huma.Register(api, ProviderClientPresetsOp, wrap[ProviderClientPresetsRequest, ProviderClientPresetsResponse]("provider.clientPresets", h))
	huma.Register(api, ProviderModelsOp, wrap[ProviderModelsRequest, ProviderModelsResponse]("provider.models", h))
	huma.Register(api, ProviderProbeOp, wrap[ProviderProbeRequest, ProviderProbeResponse]("provider.probe", h))
	huma.Register(api, ProviderRemoveOp, wrap[ProviderRemoveRequest, ProviderRemoveResponse]("provider.remove", h))
	huma.Register(api, ProviderUpdateOp, wrap[ProviderUpdateRequest, ProviderUpdateResponse]("provider.update", h))
}

// ProviderCreateRequestBody is the request body of provider.create.
type ProviderCreateRequestBody struct {
	Balance       *ProviderBalanceConfig `json:"balance,omitempty"`
	BalanceToken  *string                `json:"balanceToken,omitempty"`
	APIKey        *string                `json:"apiKey,omitempty"`
	APIKeyCommand *string                `json:"apiKeyCommand,omitempty"`
	BaseURL       *string                `json:"baseURL,omitempty"`
	DefaultModel  *string                `json:"defaultModel,omitempty"`
	DisplayName   *string                `json:"displayName,omitempty"`
	Enabled       *bool                  `json:"enabled,omitempty"`
	Headers       map[string]string      `json:"headers,omitempty"`
	Models        []ProviderModel        `json:"models,omitempty"`
	Name          string                 `json:"name,omitempty"`
	Type          string                 `json:"type"`
	Mode          *string                `json:"mode,omitempty"`
	Region        *string                `json:"region,omitempty"`
	KimiIdentity  *string                `json:"kimiIdentity,omitempty"`
	UserAgent     *string                `json:"userAgent,omitempty"`
	ClientPreset  *string                `json:"clientPreset,omitempty"`
	Proxy         *string                `json:"proxy,omitempty"`
	TimeoutMS     *int                   `json:"timeoutMS,omitempty"`
	ACP           *ProviderACPConfig     `json:"acp,omitempty"`
	// WireAPI names the openai row's wire protocol: "chat" (or empty) for
	// /chat/completions, "responses" for the Responses API.
	WireAPI *string `json:"wireAPI,omitempty"`
}

// ProviderCreateRequest is the request for POST /api/provider.
type ProviderCreateRequest struct {
	Body ProviderCreateRequestBody
}

// ProviderCreateResponse is the 200 response for provider.create.
type ProviderCreateResponse struct {
	Body ProviderCreateResponseBody
}

var ProviderCreateOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/provider",
	OperationID: "provider.create",
	Summary:     "Create provider",
	Tags:        []string{"provider"},
}

// ProviderListRequest is the request for GET /api/provider.
type ProviderListRequest struct {
	LocationDirectory string `query:"location[directory]"`
}

// ProviderListResponse is the 200 response for provider.list.
type ProviderListResponse struct {
	Body ProviderListResponseBody
}

var ProviderListOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/provider",
	OperationID: "provider.list",
	Summary:     "List providers",
	Tags:        []string{"provider"},
}

// ProviderModelsRequest is the request for POST /api/provider/{providerID}/models.
type ProviderModelsRequest struct {
	ProviderID ProviderID `path:"providerID" required:"true"`
}

// ProviderModelsResponseBody is the 200 body of provider.models.
type ProviderModelsResponseBody = []ModelInfo

// ProviderModelsResponse is the 200 response for provider.models.
type ProviderModelsResponse struct {
	Body ProviderModelsResponseBody
}

var ProviderModelsOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/provider/{providerID}/models",
	OperationID: "provider.models",
	Summary:     "Refresh provider models",
	Tags:        []string{"provider"},
}

type ProviderProbeRequest struct {
	Body struct {
		ProviderID    *ProviderID        `json:"providerID,omitempty"`
		Name          string             `json:"name,omitempty"`
		Type          string             `json:"type"`
		Mode          *string            `json:"mode,omitempty"`
		Region        *string            `json:"region,omitempty"`
		KimiIdentity  *string            `json:"kimiIdentity,omitempty"`
		APIKey        *string            `json:"apiKey,omitempty"`
		APIKeyCommand *string            `json:"apiKeyCommand,omitempty"`
		BaseURL       *string            `json:"baseURL,omitempty"`
		UserAgent     *string            `json:"userAgent,omitempty"`
		ClientPreset  *string            `json:"clientPreset,omitempty"`
		Proxy         *string            `json:"proxy,omitempty"`
		TimeoutMS     *int               `json:"timeoutMS,omitempty"`
		ACP           *ProviderACPConfig `json:"acp,omitempty"`
		DefaultModel  *string            `json:"defaultModel,omitempty"`
		WireAPI       *string            `json:"wireAPI,omitempty"`
		Headers       map[string]string  `json:"headers,omitempty"`
	}
}

type ProviderProbeResponse struct{ Body []ProviderModel }

var ProviderProbeOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/provider/probe",
	OperationID: "provider.probe",
	Summary:     "Discover models without saving a provider",
	Tags:        []string{"provider"},
}

// ProviderRemoveRequest is the request for DELETE /api/provider/{providerID}.
type ProviderRemoveRequest struct {
	ProviderID ProviderID `path:"providerID" required:"true"`
}

// ProviderRemoveResponse is the empty provider.remove response.
type ProviderRemoveResponse struct{}

var ProviderRemoveOp = huma.Operation{
	Method:      http.MethodDelete,
	Path:        "/api/provider/{providerID}",
	OperationID: "provider.remove",
	Summary:     "Remove provider",
	Tags:        []string{"provider"},
}

// ProviderUpdateRequestBody is the request body of provider.update.
type ProviderUpdateRequestBody struct {
	Balance       *ProviderBalanceConfig `json:"balance,omitempty"`
	BalanceToken  *string                `json:"balanceToken,omitempty"`
	APIKey        *string                `json:"apiKey,omitempty"`
	APIKeyCommand *string                `json:"apiKeyCommand,omitempty"`
	BaseURL       *string                `json:"baseURL,omitempty"`
	DefaultModel  *string                `json:"defaultModel,omitempty"`
	DisplayName   *string                `json:"displayName,omitempty"`
	Enabled       *bool                  `json:"enabled,omitempty"`
	Headers       map[string]string      `json:"headers,omitempty"`
	Models        []ProviderModel        `json:"models,omitempty"`
	Name          *string                `json:"name,omitempty"`
	Type          *string                `json:"type,omitempty"`
	Mode          *string                `json:"mode,omitempty"`
	Region        *string                `json:"region,omitempty"`
	KimiIdentity  *string                `json:"kimiIdentity,omitempty"`
	UserAgent     *string                `json:"userAgent,omitempty"`
	ClientPreset  *string                `json:"clientPreset,omitempty"`
	Proxy         *string                `json:"proxy,omitempty"`
	TimeoutMS     *int                   `json:"timeoutMS,omitempty"`
	ACP           *ProviderACPConfig     `json:"acp,omitempty"`
	// WireAPI names the openai row's wire protocol: "chat" (or empty) for
	// /chat/completions, "responses" for the Responses API.
	WireAPI *string `json:"wireAPI,omitempty"`
}

// ProviderUpdateRequest is the request for PATCH /api/provider/{providerID}.
type ProviderUpdateRequest struct {
	ProviderID ProviderID `path:"providerID" required:"true"`
	Body       ProviderUpdateRequestBody
}

// ProviderUpdateResponse is the 200 response for provider.update.
type ProviderUpdateResponse struct {
	Body ProviderUpdateResponseBody
}

var ProviderUpdateOp = huma.Operation{
	Method:      http.MethodPatch,
	Path:        "/api/provider/{providerID}",
	OperationID: "provider.update",
	Summary:     "Update provider",
	Tags:        []string{"provider"},
}

// ProviderClientPresetHeader is one request header of a preset.
type ProviderClientPresetHeader struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// ProviderClientPreset is one simulated client fingerprint the settings screen
// offers for an openai or deepseek row.
//
// The list is static data served by the binary (internal/clientpreset), not a
// stored row: picking one only writes its id onto the row as clientPreset.
type ProviderClientPreset struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Family string `json:"family"`
	// Note says what the fingerprint is and why it exists.
	Note string `json:"note"`
	// Source names the reference file the headers were taken from.
	Source  string                       `json:"source"`
	Headers []ProviderClientPresetHeader `json:"headers"`
}

// ProviderClientPresetsRequest is the request for GET /api/provider/client-presets.
type ProviderClientPresetsRequest struct{}

// ProviderClientPresetsResponseBody is the 200 body of provider.clientPresets.
//
// `data` holds the presets and keeps the envelope (a list), while source and
// note describe the catalogue as a whole.
type ProviderClientPresetsResponseBody struct {
	Data []ProviderClientPreset `json:"data"`
	// Source is where the fingerprints were measured.
	Source string `json:"source"`
	// Note is the catalogue's own description.
	Note string `json:"note"`
}

// ProviderClientPresetsResponse is the 200 response for provider.clientPresets.
type ProviderClientPresetsResponse struct {
	Body ProviderClientPresetsResponseBody
}

var ProviderClientPresetsOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/provider/client-presets",
	OperationID: "provider.clientPresets",
	Summary:     "List simulated client fingerprints",
	Tags:        []string{"provider"},
}
