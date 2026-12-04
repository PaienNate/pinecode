package contract

import (
	"context"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/sse"
)

// streamKeepAlive is how often the event stream repeats an event so an idle
// connection is not dropped by a proxy or a browser's idle timer. SSE comments
// are not part of the sender API, so a real event doubles as the keep-alive.
const streamKeepAlive = 25 * time.Second

// sseEvents declares the event types the stream can carry. The stream reports
// one thing: that it is alive.
var sseEvents = map[string]any{
	"server.connected": map[string]any{},
}

// registerSSE mounts an event stream operation.
//
// huma's sse package owns the framing and the per-frame flush; the handler blocks
// for as long as the stream lives, which is what keeps the connection open for
// the UI's sync layer.
func registerSSE(api huma.API, op huma.Operation) {
	sse.Register(api, op, sseEvents, func(ctx context.Context, in *EventSubscribeRequest, send sse.Sender) {
		emit := func() bool {
			return send.Data(map[string]any{
				"type":    "server.connected",
				"created": time.Now().UnixMilli(),
			}) == nil
		}

		if !emit() {
			return
		}

		// Everything the server does while a stream is open — a prompt turn, a
		// provider change — arrives through the hub.
		events, cancel := SubscribeEvents()
		defer cancel()

		ticker := time.NewTicker(streamKeepAlive)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case event, ok := <-events:
				if !ok {
					return
				}
				if send.Data(event) != nil {
					return
				}
			case <-ticker.C:
				if !emit() {
					return
				}
			}
		}
	})
}
