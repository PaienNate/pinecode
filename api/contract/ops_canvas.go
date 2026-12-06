package contract

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
)

type CanvasReference struct {
	File  string `json:"file"`
	Frame string `json:"frame,omitempty"`
}
type CanvasShowBody struct {
	Path   string `json:"path"`
	File   string `json:"file,omitempty"`
	Device string `json:"device,omitempty"`
}
type CanvasShowRequest struct {
	SessionID string `path:"sessionID"`
	Body      CanvasShowBody
}
type CanvasShowResponse struct{ Body CanvasReference }
type CanvasFrameBody struct {
	CanvasReference
	Token string `json:"token,omitempty"`
}
type CanvasFrameRequest struct {
	SessionID string `path:"sessionID"`
	Body      CanvasFrameBody
}
type CanvasFrameResponse struct {
	Body struct {
		URL   string `json:"url"`
		Stamp string `json:"stamp"`
	}
}
type CanvasConsoleEntry struct {
	Level   string `json:"level"`
	Message string `json:"message"`
}
type CanvasReportBody struct {
	Token   string               `json:"token"`
	Stamp   string               `json:"stamp"`
	Loaded  bool                 `json:"loaded"`
	Closed  bool                 `json:"closed,omitempty"`
	Title   string               `json:"title,omitempty"`
	Console []CanvasConsoleEntry `json:"console,omitempty"`
}
type CanvasReportRequest struct {
	SessionID string `path:"sessionID"`
	Body      CanvasReportBody
}
type CanvasReportResponse struct{}
type CanvasResourceRequest struct {
	Token string
	Path  string
}

func RegisterCanvas(api huma.API, h Handler) {
	op := func(name string) huma.Operation {
		return huma.Operation{Method: http.MethodPost, Path: "/api/session/{sessionID}/canvas/" + name, OperationID: "session.canvas." + name, Tags: []string{"canvas"}, MaxBodyBytes: 64 << 10}
	}
	huma.Register(api, op("show"), wrap[CanvasShowRequest, CanvasShowResponse]("session.canvas.show", h))
	huma.Register(api, op("frame"), wrap[CanvasFrameRequest, CanvasFrameResponse]("session.canvas.frame", h))
	huma.Register(api, op("report"), wrap[CanvasReportRequest, CanvasReportResponse]("session.canvas.report", h))
	type resourceRequest struct {
		Token string `path:"token"`
		Path  string `path:"path"`
	}
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		op := huma.Operation{Method: method, Path: "/api/canvas/frame/{token}/*path", OperationID: "canvas.resource." + method, Hidden: true, Responses: fileResponses()}
		serve := wrap[CanvasResourceRequest, FsReadResponse]("canvas.resource", h)
		huma.Register(api, op, func(ctx context.Context, in *resourceRequest) (*FsReadResponse, error) {
			return serve(ctx, &CanvasResourceRequest{Token: in.Token, Path: in.Path})
		})
	}
}
