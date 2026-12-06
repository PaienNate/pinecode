package contract

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
)

const streamKeepAlive = 15 * time.Second

type streamAuthorizationKey struct{}

// StreamAuthorizationKey identifies a stream revalidation callback in the request context.
var StreamAuthorizationKey = streamAuthorizationKey{}

func registerSSE(api huma.API, op huma.Operation) {
	op.Responses = map[string]*huma.Response{"200": {Description: "Session and server events", Content: map[string]*huma.MediaType{"text/event-stream": {Schema: &huma.Schema{Type: huma.TypeString}}}}}
	huma.Register(api, op, func(_ context.Context, in *EventSubscribeRequest) (*huma.StreamResponse, error) {
		return &huma.StreamResponse{Body: func(ctx huma.Context) {
			writer, ok := ctx.BodyWriter().(http.ResponseWriter)
			if !ok {
				ctx.SetStatus(http.StatusInternalServerError)
				return
			}
			ctx.SetHeader("Content-Type", "text/event-stream")
			ctx.SetHeader("Cache-Control", "no-cache, no-transform")
			ctx.SetHeader("X-Accel-Buffering", "no")
			events, cancel := SubscribeEvents()
			defer cancel()
			ticker := time.NewTicker(streamKeepAlive)
			defer ticker.Stop()
			controller := http.NewResponseController(writer)
			send := func(frame string) error {
				if valid, ok := ctx.Context().Value(StreamAuthorizationKey).(func() bool); ok && !valid() {
					return errors.New("workbench session no longer valid")
				}
				if err := controller.SetWriteDeadline(time.Now().Add(5 * time.Second)); err != nil && !errors.Is(err, http.ErrNotSupported) {
					return err
				}
				if _, err := io.WriteString(writer, frame); err != nil {
					return err
				}
				return controller.Flush()
			}
			_ = writeEventStream(ctx.Context(), events, ticker.C, in.Types, send)
		}}, nil
	})
}

// A failed write terminates the connection; the client then reconnects and hydrates state.
func writeEventStream(ctx context.Context, events <-chan map[string]any, ticks <-chan time.Time, types string, send func(string) error) error {
	emit := func(event map[string]any) error {
		data, err := json.Marshal(event)
		if err != nil {
			return err
		}
		return send(fmt.Sprintf("data: %s\n\n", data))
	}
	if err := emit(map[string]any{"id": nextEventID(), "created": time.Now().UnixMilli(), "type": "server.connected", "data": map[string]string{"stream": nextEventID()}}); err != nil {
		return err
	}
	selected := map[string]bool{}
	for _, t := range strings.Split(types, ",") {
		if t = strings.TrimSpace(t); t != "" {
			selected[t] = true
		}
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticks:
			if err := send(": heartbeat\n\n"); err != nil {
				return err
			}
		case event, ok := <-events:
			if !ok {
				return nil
			}
			kind, _ := event["type"].(string)
			if len(selected) > 0 && !selected[kind] {
				continue
			}
			if err := emit(event); err != nil {
				return err
			}
		}
	}
}
