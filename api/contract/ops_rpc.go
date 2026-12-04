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

// RegisterRpc mounts the rpc operations. Every handler goes through the
// dispatcher, so an operation that is not implemented yet still answers with
// a valid, empty body instead of a 404 the UI cannot render.
func RegisterRpc(api huma.API, h Handler) {
	huma.Register(api, RpcCallOp, wrap[RpcCallRequest, RpcCallResponse]("rpc.call", h))
}

// RpcCallRequest is the request for POST /api/rpc/{rpcID}/{method}.
type RpcCallRequest struct {
	RPCID             string `path:"rpcID" required:"true"`
	Method            string `path:"method" required:"true"`
	LocationDirectory string `query:"location[directory]"`
	Body              RpcInput
}

// RpcCallResponseBody is the 200 body of rpc.call.
type RpcCallResponseBody = RpcOutput

// RpcCallResponse is the 200 response for rpc.call.
type RpcCallResponse struct {
	Body RpcCallResponseBody
}

var RpcCallOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/rpc/{rpcID}/{method}",
	OperationID: "rpc.call",
	Summary:     "Call a plugin RPC",
	Tags:        []string{"rpc"},
}
