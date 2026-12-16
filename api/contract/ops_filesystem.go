// These types are the wire contract the web UI expects, and this package is the
// authority the TypeScript client is generated from: the UI is built out of what
// this package serves. Field names, optionality and shapes must match the
// frontend exactly, because it deserialises them without a schema check: a
// renamed field fails silently in the browser.

package contract

import (
	"context"
	"net/http"
	"strings"

	"github.com/danielgtaylor/huma/v2"
)

// RegisterFilesystem mounts the filesystem operations. Every handler goes through the
// dispatcher, so an operation that is not implemented yet still answers with
// a valid, empty body instead of a 404 the UI cannot render.
func RegisterFilesystem(api huma.API, h Handler) {
	huma.Register(api, ExperimentalFsUnwatchOp, wrap[ExperimentalFsUnwatchRequest, ExperimentalFsUnwatchResponse]("experimental.fs.unwatch", h))
	huma.Register(api, ExperimentalFsWatchOp, wrap[ExperimentalFsWatchRequest, ExperimentalFsWatchResponse]("experimental.fs.watch", h))
	registerOptionalRawBody(api, ExperimentalFsWriteOp, wrap[ExperimentalFsWriteRequest, ExperimentalFsWriteResponse]("experimental.fs.write", h))
	registerOptionalRawBody(api, FsUploadOp, wrap[FsUploadRequest, FsUploadResponse]("fs.upload", h))
	huma.Register(api, FsMkdirOp, wrap[FsMkdirRequest, FsMkdirResponse]("fs.mkdir", h))
	huma.Register(api, FsRenameOp, wrap[FsRenameRequest, FsRenameResponse]("fs.rename", h))
	huma.Register(api, FsFindOp, wrap[FsFindRequest, FsFindResponse]("fs.find", h))
	huma.Register(api, FsListOp, wrap[FsListRequest, FsListResponse]("fs.list", h))
	huma.Register(api, FsReadOp, wrap[FsReadRequest, FsReadResponse]("fs.read", h))
	// Media elements need a path URL for range reads and cannot use the SDK.
	type mediaRequest struct {
		Path      string `path:"path"`
		Directory string `query:"location[directory]"`
	}
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		op := FsReadOp
		op.Hidden = true
		op.Path = "/api/fs/read/*path"
		op.Method = method
		op.OperationID = "media." + method
		huma.Register(api, op, func(ctx context.Context, req *mediaRequest) (*FsReadResponse, error) {
			return wrap[FsReadRequest, FsReadResponse]("fs.read", h)(ctx, &FsReadRequest{Path: strings.TrimPrefix(req.Path, "/"), LocationDirectory: req.Directory})
		})
	}
}

// ExperimentalFsUnwatchRequestBody is the request body of experimental.fs.unwatch.
type ExperimentalFsUnwatchRequestBody struct {
	Path string `json:"path"`
}

// ExperimentalFsUnwatchRequest is the request for DELETE /api/experimental/fs/watch.
type ExperimentalFsUnwatchRequest struct {
	LocationDirectory string `query:"location[directory]"`
	Body              ExperimentalFsUnwatchRequestBody
}

// ExperimentalFsUnwatchResponse is the empty experimental.fs.unwatch response.
type ExperimentalFsUnwatchResponse struct{}

var ExperimentalFsUnwatchOp = huma.Operation{
	Method:      http.MethodDelete,
	Path:        "/api/experimental/fs/watch",
	OperationID: "experimental.fs.unwatch",
	Summary:     "Unwatch file",
	Tags:        []string{"filesystem"},
}

// ExperimentalFsWatchRequestBody is the request body of experimental.fs.watch.
type ExperimentalFsWatchRequestBody struct {
	Path string `json:"path"`
}

// ExperimentalFsWatchRequest is the request for POST /api/experimental/fs/watch.
type ExperimentalFsWatchRequest struct {
	LocationDirectory string `query:"location[directory]"`
	Body              ExperimentalFsWatchRequestBody
}

// ExperimentalFsWatchResponse is the empty experimental.fs.watch response.
type ExperimentalFsWatchResponse struct{}

var ExperimentalFsWatchOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/experimental/fs/watch",
	OperationID: "experimental.fs.watch",
	Summary:     "Watch file",
	Tags:        []string{"filesystem"},
}

// ExperimentalFsWriteRequest is the request for POST /api/experimental/fs/write.
type ExperimentalFsWriteRequest struct {
	RawBody           []byte `contentType:"application/octet-stream"`
	LocationDirectory string `query:"location[directory]"`
	Path              string `query:"path" required:"true"`
}

// ExperimentalFsWriteResponse is the 200 response for experimental.fs.write.
type ExperimentalFsWriteResponse struct {
	Body ExperimentalFsWriteResponseBody
}

var ExperimentalFsWriteOp = huma.Operation{
	Method:       http.MethodPost,
	Path:         "/api/experimental/fs/write",
	OperationID:  "experimental.fs.write",
	MaxBodyBytes: 20 << 20,
	Summary:      "Write file",
	Tags:         []string{"filesystem"},
}

const MaxUploadBytes = 20 << 20

type FsUploadRequest struct {
	RawBody           []byte `contentType:"application/octet-stream"`
	LocationDirectory string `query:"location[directory]"`
	Path              string `query:"path" required:"true"`
}

type FsUploadResponse struct {
	Body FsUploadResult
}

type FsUploadResult struct {
	Path string `json:"path"`
}

var FsUploadOp = huma.Operation{
	Method:       http.MethodPost,
	Path:         "/api/fs/upload",
	OperationID:  "fs.upload",
	MaxBodyBytes: MaxUploadBytes,
	Summary:      "Upload a new file without overwriting",
	Tags:         []string{"filesystem"},
}

type FsMkdirRequestBody struct {
	Path string `json:"path"`
}

type FsMkdirRequest struct {
	LocationDirectory string `query:"location[directory]"`
	Body              FsMkdirRequestBody
}

type FsMkdirResponse struct {
	Body FsUploadResult
}

var FsMkdirOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/fs/mkdir",
	OperationID: "fs.mkdir",
	Summary:     "Create a directory",
	Tags:        []string{"filesystem"},
}

type FsRenameRequestBody struct {
	From string `json:"from"`
	To   string `json:"to"`
}

type FsRenameRequest struct {
	LocationDirectory string `query:"location[directory]"`
	Body              FsRenameRequestBody
}

type FsRenameResponse struct {
	Body FsUploadResult
}

var FsRenameOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/fs/rename",
	OperationID: "fs.rename",
	Summary:     "Rename a file or directory",
	Tags:        []string{"filesystem"},
}

// FsFindRequest is the request for GET /api/fs/find.
type FsFindRequest struct {
	LocationDirectory string `query:"location[directory]"`
	Query             string `query:"query"`
	Type              string `query:"type"`
	Limit             string `query:"limit"`
}

// FsFindResponse is the 200 response for fs.find.
type FsFindResponse struct {
	Body FsFindResponseBody
}

var FsFindOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/fs/find",
	OperationID: "fs.find",
	Summary:     "Find files",
	Tags:        []string{"filesystem"},
}

// FsListRequest is the request for GET /api/fs/list.
type FsListRequest struct {
	LocationDirectory string `query:"location[directory]"`
	Path              string `query:"path"`
}

// FsListResponse is the 200 response for fs.list.
type FsListResponse struct {
	Body FsListResponseBody
}

var FsListOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/fs/list",
	OperationID: "fs.list",
	Summary:     "List directory",
	Tags:        []string{"filesystem"},
}

// FsReadRequest is the request for GET /api/fs/read/*.
type FsReadRequest struct {
	Path              string `query:"path" required:"true"`
	LocationDirectory string `query:"location[directory]"`
}

// FsReadResponse streams the 200 response for fs.read as application/octet-stream.
// Body writes the response; huma streams whatever it writes.
type FsReadResponse struct {
	Body func(huma.Context)
}

var FsReadOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/fs/content",
	Responses:   fileResponses(),
	OperationID: "fs.read",
	Summary:     "Read file",
	Tags:        []string{"filesystem"},
}

func fileResponses() map[string]*huma.Response {
	return map[string]*huma.Response{"200": {Description: "File contents", Content: map[string]*huma.MediaType{"application/octet-stream": {Schema: &huma.Schema{Type: "string", Format: "binary"}}}}}
}

func registerOptionalRawBody[I, O any](api huma.API, op huma.Operation, handler func(context.Context, *I) (*O, error)) {
	op.RequestBody = &huma.RequestBody{}
	huma.Register(api, op, handler)
	// Huma marks all RawBody operations required during registration. An empty
	// byte stream is a valid file, so leave the shared request body optional.
	op.RequestBody.Required = false
}

func registerFileUpload[I any](api huma.API, op huma.Operation, handler func(context.Context, *I) (*FsUploadResponse, error)) {
	registerOptionalRawBody(api, op, handler)
}
