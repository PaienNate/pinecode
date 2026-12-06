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

// RegisterCredential mounts the credential operations. Every handler goes through the
// dispatcher, so an operation that is not implemented yet still answers with
// a valid, empty body instead of a 404 the UI cannot render.
func RegisterCredential(api huma.API, h Handler) {
	huma.Register(api, CredentialActivateOp, wrap[CredentialActivateRequest, CredentialActivateResponse]("credential.activate", h))
	huma.Register(api, CredentialRemoveOp, wrap[CredentialRemoveRequest, CredentialRemoveResponse]("credential.remove", h))
	huma.Register(api, CredentialUpdateOp, wrap[CredentialUpdateRequest, CredentialUpdateResponse]("credential.update", h))
}

// CredentialActivateRequest is the request for POST /api/credential/{credentialID}/activate.
type CredentialActivateRequest struct {
	CredentialID CredentialID `path:"credentialID" required:"true"`
}

// CredentialActivateResponse is the empty credential.activate response.
type CredentialActivateResponse struct{}

var CredentialActivateOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/credential/{credentialID}/activate",
	OperationID: "credential.activate",
	Summary:     "Activate credential",
	Tags:        []string{"credential"},
}

// CredentialRemoveRequest is the request for DELETE /api/credential/{credentialID}.
type CredentialRemoveRequest struct {
	CredentialID CredentialID `path:"credentialID" required:"true"`
}

// CredentialRemoveResponse is the empty credential.remove response.
type CredentialRemoveResponse struct{}

var CredentialRemoveOp = huma.Operation{
	Method:      http.MethodDelete,
	Path:        "/api/credential/{credentialID}",
	OperationID: "credential.remove",
	Summary:     "Remove credential",
	Tags:        []string{"credential"},
}

// CredentialUpdateRequestBody is the request body of credential.update.
type CredentialUpdateRequestBody struct {
	Label string `json:"label"`
}

// CredentialUpdateRequest is the request for PATCH /api/credential/{credentialID}.
type CredentialUpdateRequest struct {
	CredentialID CredentialID `path:"credentialID" required:"true"`
	Body         CredentialUpdateRequestBody
}

// CredentialUpdateResponse is the empty credential.update response.
type CredentialUpdateResponse struct{}

var CredentialUpdateOp = huma.Operation{
	Method:      http.MethodPatch,
	Path:        "/api/credential/{credentialID}",
	OperationID: "credential.update",
	Summary:     "Update credential",
	Tags:        []string{"credential"},
}
