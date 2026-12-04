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

// RegisterDebug mounts the debug operations. Every handler goes through the
// dispatcher, so an operation that is not implemented yet still answers with
// a valid, empty body instead of a 404 the UI cannot render.
func RegisterDebug(api huma.API, h Handler) {
	huma.Register(api, DebugHeapDumpOp, wrap[DebugHeapDumpRequest, DebugHeapDumpResponse]("debug.heapDump", h))
}

// DebugHeapDumpRequest is the request for POST /api/debug/heap-dump.
type DebugHeapDumpRequest struct {
	Directory string `query:"directory"`
}

// DebugHeapDumpResponse is the 200 response for debug.heapDump.
type DebugHeapDumpResponse struct {
	Body DebugHeapDumpResponseBody
}

var DebugHeapDumpOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/debug/heap-dump",
	OperationID: "debug.heapDump",
	Summary:     "Write a heap snapshot",
	Tags:        []string{"debug"},
}
