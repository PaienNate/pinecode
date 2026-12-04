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

// RegisterServer mounts the server operations. Every handler goes through the
// dispatcher, so an operation that is not implemented yet still answers with
// a valid, empty body instead of a 404 the UI cannot render.
func RegisterServer(api huma.API, h Handler) {
	huma.Register(api, ServerConnectOp, wrap[ServerConnectRequest, ServerConnectResponse]("server.connect", h))
	huma.Register(api, ServerInfoOp, wrap[ServerInfoRequest, ServerInfoResponse]("server.info", h))
	huma.Register(api, ServerPairOp, wrap[ServerPairRequest, ServerPairResponse]("server.pair", h))
}

// ServerConnectRequest is the request for GET /auth/connect/{code}.
type ServerConnectRequest struct {
	Code string `path:"code" required:"true"`
}

// ServerConnectResponseBody is the 200 body of server.connect.
type ServerConnectResponseBody = PairingSession

// ServerConnectResponse is the 200 response for server.connect.
type ServerConnectResponse struct {
	Body ServerConnectResponseBody
}

var ServerConnectOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/auth/connect/{code}",
	OperationID: "server.connect",
	Summary:     "Redeem pairing code",
	Tags:        []string{"server"},
}

// ServerInfoRequest is the request for GET /api/info.
type ServerInfoRequest struct {
	_ struct{} `json:"-"`
}

// ServerInfoResponseBody is the 200 body of server.info.
type ServerInfoResponseBody = ServerInfo

// ServerInfoResponse is the 200 response for server.info.
type ServerInfoResponse struct {
	Body ServerInfoResponseBody
}

var ServerInfoOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/info",
	OperationID: "server.info",
	Summary:     "Get server info",
	Tags:        []string{"server"},
}

// ServerPairRequest is the request for POST /api/pair.
type ServerPairRequest struct {
	_ struct{} `json:"-"`
}

// ServerPairResponseBody is the 200 body of server.pair.
type ServerPairResponseBody = PairingCode

// ServerPairResponse is the 200 response for server.pair.
type ServerPairResponse struct {
	Body ServerPairResponseBody
}

var ServerPairOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/pair",
	OperationID: "server.pair",
	Summary:     "Create pairing code",
	Tags:        []string{"server"},
}
