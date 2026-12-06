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

// RegisterIntegration mounts the integration operations. Every handler goes through the
// dispatcher, so an operation that is not implemented yet still answers with
// a valid, empty body instead of a 404 the UI cannot render.
func RegisterIntegration(api huma.API, h Handler) {
	huma.Register(api, IntegrationCommandCancelOp, wrap[IntegrationCommandCancelRequest, IntegrationCommandCancelResponse]("integration.command.cancel", h))
	huma.Register(api, IntegrationCommandConnectOp, wrap[IntegrationCommandConnectRequest, IntegrationCommandConnectResponse]("integration.command.connect", h))
	huma.Register(api, IntegrationCommandStatusOp, wrap[IntegrationCommandStatusRequest, IntegrationCommandStatusResponse]("integration.command.status", h))
	huma.Register(api, IntegrationConnectExternalOp, wrap[IntegrationConnectExternalRequest, IntegrationConnectExternalResponse]("integration.connect.external", h))
	huma.Register(api, IntegrationConnectKeyOp, wrap[IntegrationConnectKeyRequest, IntegrationConnectKeyResponse]("integration.connect.key", h))
	huma.Register(api, IntegrationGetOp, wrap[IntegrationGetRequest, IntegrationGetResponse]("integration.get", h))
	huma.Register(api, IntegrationListOp, wrap[IntegrationListRequest, IntegrationListResponse]("integration.list", h))
	huma.Register(api, IntegrationOauthCancelOp, wrap[IntegrationOauthCancelRequest, IntegrationOauthCancelResponse]("integration.oauth.cancel", h))
	huma.Register(api, IntegrationOauthCompleteOp, wrap[IntegrationOauthCompleteRequest, IntegrationOauthCompleteResponse]("integration.oauth.complete", h))
	huma.Register(api, IntegrationOauthConnectOp, wrap[IntegrationOauthConnectRequest, IntegrationOauthConnectResponse]("integration.oauth.connect", h))
	huma.Register(api, IntegrationOauthStatusOp, wrap[IntegrationOauthStatusRequest, IntegrationOauthStatusResponse]("integration.oauth.status", h))
}

// IntegrationCommandCancelRequest is the request for DELETE /api/integration/{integrationID}/connect/command/{attemptID}.
type IntegrationCommandCancelRequest struct {
	IntegrationID     IntegrationID        `path:"integrationID" required:"true"`
	AttemptID         IntegrationAttemptID `path:"attemptID" required:"true"`
	LocationDirectory string               `query:"location[directory]"`
}

// IntegrationCommandCancelResponse is the empty integration.command.cancel response.
type IntegrationCommandCancelResponse struct{}

var IntegrationCommandCancelOp = huma.Operation{
	Method:      http.MethodDelete,
	Path:        "/api/integration/{integrationID}/connect/command/{attemptID}",
	OperationID: "integration.command.cancel",
	Summary:     "Cancel command connection",
	Tags:        []string{"integration"},
}

// IntegrationCommandConnectRequestBody is the request body of integration.command.connect.
type IntegrationCommandConnectRequestBody struct {
	Label    *string             `json:"label,omitempty"`
	MethodID IntegrationMethodID `json:"methodID"`
}

// IntegrationCommandConnectRequest is the request for POST /api/integration/{integrationID}/connect/command.
type IntegrationCommandConnectRequest struct {
	IntegrationID     IntegrationID `path:"integrationID" required:"true"`
	LocationDirectory string        `query:"location[directory]"`
	Body              IntegrationCommandConnectRequestBody
}

// IntegrationCommandConnectResponse is the 200 response for integration.command.connect.
type IntegrationCommandConnectResponse struct {
	Body IntegrationCommandConnectResponseBody
}

var IntegrationCommandConnectOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/integration/{integrationID}/connect/command",
	OperationID: "integration.command.connect",
	Summary:     "Begin command connection",
	Tags:        []string{"integration"},
}

// IntegrationCommandStatusRequest is the request for GET /api/integration/{integrationID}/connect/command/{attemptID}.
type IntegrationCommandStatusRequest struct {
	IntegrationID     IntegrationID        `path:"integrationID" required:"true"`
	AttemptID         IntegrationAttemptID `path:"attemptID" required:"true"`
	LocationDirectory string               `query:"location[directory]"`
}

// IntegrationCommandStatusResponse is the 200 response for integration.command.status.
type IntegrationCommandStatusResponse struct {
	Body IntegrationCommandStatusResponseBody
}

var IntegrationCommandStatusOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/integration/{integrationID}/connect/command/{attemptID}",
	OperationID: "integration.command.status",
	Summary:     "Get command attempt status",
	Tags:        []string{"integration"},
}

// IntegrationConnectExternalRequestBody is the request body of integration.connect.external.
type IntegrationConnectExternalRequestBody struct {
	Answer   *FormAnswer         `json:"answer,omitempty"`
	Label    *string             `json:"label,omitempty"`
	MethodID IntegrationMethodID `json:"methodID"`
}

// IntegrationConnectExternalRequest is the request for POST /api/integration/{integrationID}/connect/external.
type IntegrationConnectExternalRequest struct {
	IntegrationID     IntegrationID `path:"integrationID" required:"true"`
	LocationDirectory string        `query:"location[directory]"`
	Body              IntegrationConnectExternalRequestBody
}

// IntegrationConnectExternalResponse is the empty integration.connect.external response.
type IntegrationConnectExternalResponse struct{}

var IntegrationConnectExternalOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/integration/{integrationID}/connect/external",
	OperationID: "integration.connect.external",
	Summary:     "Connect with external credentials",
	Tags:        []string{"integration"},
}

// IntegrationConnectKeyRequestBody is the request body of integration.connect.key.
type IntegrationConnectKeyRequestBody struct {
	Answer *FormAnswer `json:"answer,omitempty"`
	Key    string      `json:"key"`
	Label  *string     `json:"label,omitempty"`
}

// IntegrationConnectKeyRequest is the request for POST /api/integration/{integrationID}/connect/key.
type IntegrationConnectKeyRequest struct {
	IntegrationID     IntegrationID `path:"integrationID" required:"true"`
	LocationDirectory string        `query:"location[directory]"`
	Body              IntegrationConnectKeyRequestBody
}

// IntegrationConnectKeyResponse is the empty integration.connect.key response.
type IntegrationConnectKeyResponse struct{}

var IntegrationConnectKeyOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/integration/{integrationID}/connect/key",
	OperationID: "integration.connect.key",
	Summary:     "Connect with key",
	Tags:        []string{"integration"},
}

// IntegrationGetRequest is the request for GET /api/integration/{integrationID}.
type IntegrationGetRequest struct {
	IntegrationID     IntegrationID `path:"integrationID" required:"true"`
	LocationDirectory string        `query:"location[directory]"`
}

// IntegrationGetResponse is the 200 response for integration.get.
type IntegrationGetResponse struct {
	Body IntegrationGetResponseBody
}

var IntegrationGetOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/integration/{integrationID}",
	OperationID: "integration.get",
	Summary:     "Get integration",
	Tags:        []string{"integration"},
}

// IntegrationListRequest is the request for GET /api/integration.
type IntegrationListRequest struct {
	LocationDirectory string `query:"location[directory]"`
}

// IntegrationListResponse is the 200 response for integration.list.
type IntegrationListResponse struct {
	Body IntegrationListResponseBody
}

var IntegrationListOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/integration",
	OperationID: "integration.list",
	Summary:     "List integrations",
	Tags:        []string{"integration"},
}

// IntegrationOauthCancelRequest is the request for DELETE /api/integration/{integrationID}/connect/oauth/{attemptID}.
type IntegrationOauthCancelRequest struct {
	IntegrationID     IntegrationID        `path:"integrationID" required:"true"`
	AttemptID         IntegrationAttemptID `path:"attemptID" required:"true"`
	LocationDirectory string               `query:"location[directory]"`
}

// IntegrationOauthCancelResponse is the empty integration.oauth.cancel response.
type IntegrationOauthCancelResponse struct{}

var IntegrationOauthCancelOp = huma.Operation{
	Method:      http.MethodDelete,
	Path:        "/api/integration/{integrationID}/connect/oauth/{attemptID}",
	OperationID: "integration.oauth.cancel",
	Summary:     "Cancel OAuth connection",
	Tags:        []string{"integration"},
}

// IntegrationOauthCompleteRequestBody is the request body of integration.oauth.complete.
type IntegrationOauthCompleteRequestBody struct {
	Code *string `json:"code,omitempty"`
}

// IntegrationOauthCompleteRequest is the request for POST /api/integration/{integrationID}/connect/oauth/{attemptID}/complete.
type IntegrationOauthCompleteRequest struct {
	IntegrationID     IntegrationID        `path:"integrationID" required:"true"`
	AttemptID         IntegrationAttemptID `path:"attemptID" required:"true"`
	LocationDirectory string               `query:"location[directory]"`
	Body              IntegrationOauthCompleteRequestBody
}

// IntegrationOauthCompleteResponse is the empty integration.oauth.complete response.
type IntegrationOauthCompleteResponse struct{}

var IntegrationOauthCompleteOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/integration/{integrationID}/connect/oauth/{attemptID}/complete",
	OperationID: "integration.oauth.complete",
	Summary:     "Complete OAuth connection",
	Tags:        []string{"integration"},
}

// IntegrationOauthConnectRequestBody is the request body of integration.oauth.connect.
type IntegrationOauthConnectRequestBody struct {
	Answer   *FormAnswer         `json:"answer,omitempty"`
	Label    *string             `json:"label,omitempty"`
	MethodID IntegrationMethodID `json:"methodID"`
}

// IntegrationOauthConnectRequest is the request for POST /api/integration/{integrationID}/connect/oauth.
type IntegrationOauthConnectRequest struct {
	IntegrationID     IntegrationID `path:"integrationID" required:"true"`
	LocationDirectory string        `query:"location[directory]"`
	Body              IntegrationOauthConnectRequestBody
}

// IntegrationOauthConnectResponse is the 200 response for integration.oauth.connect.
type IntegrationOauthConnectResponse struct {
	Body IntegrationOauthConnectResponseBody
}

var IntegrationOauthConnectOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/integration/{integrationID}/connect/oauth",
	OperationID: "integration.oauth.connect",
	Summary:     "Begin OAuth connection",
	Tags:        []string{"integration"},
}

// IntegrationOauthStatusRequest is the request for GET /api/integration/{integrationID}/connect/oauth/{attemptID}.
type IntegrationOauthStatusRequest struct {
	IntegrationID     IntegrationID        `path:"integrationID" required:"true"`
	AttemptID         IntegrationAttemptID `path:"attemptID" required:"true"`
	LocationDirectory string               `query:"location[directory]"`
}

// IntegrationOauthStatusResponse is the 200 response for integration.oauth.status.
type IntegrationOauthStatusResponse struct {
	Body IntegrationOauthStatusResponseBody
}

var IntegrationOauthStatusOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/integration/{integrationID}/connect/oauth/{attemptID}",
	OperationID: "integration.oauth.status",
	Summary:     "Get OAuth attempt status",
	Tags:        []string{"integration"},
}
