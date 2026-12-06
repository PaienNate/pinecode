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

// RegisterEvent mounts the event operations. Every handler goes through the
// dispatcher, so an operation that is not implemented yet still answers with
// a valid, empty body instead of a 404 the UI cannot render.
func RegisterEvent(api huma.API, h Handler) {
	registerSSE(api, EventSubscribeOp)
}

// EventSubscribeRequest is the request for GET /api/event.
type EventSubscribeRequest struct {
	Types string `query:"types"`
}

// EventSubscribeResponse streams the 200 response for event.subscribe as text/event-stream.
// Body writes the response; huma streams whatever it writes.
type EventSubscribeResponse struct {
	Body func(huma.Context)
}

var EventSubscribeOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/event",
	OperationID: "event.subscribe",
	Summary:     "Subscribe to events",
	Tags:        []string{"event"},
}
