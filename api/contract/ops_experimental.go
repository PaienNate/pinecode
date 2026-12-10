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

// RegisterExperimental mounts the experimental operations. Every handler goes through the
// dispatcher, so an operation that is not implemented yet still answers with
// a valid, empty body instead of a 404 the UI cannot render.
func RegisterExperimental(api huma.API, h Handler) {
	huma.Register(api, ExperimentalJobCancelOp, wrap[ExperimentalJobCancelRequest, ExperimentalJobCancelResponse]("experimental.job.cancel", h))
	huma.Register(api, ExperimentalJobListOp, wrap[ExperimentalJobListRequest, ExperimentalJobListResponse]("experimental.job.list", h))
	huma.Register(api, ExperimentalMediaGetOp, wrap[ExperimentalMediaGetRequest, ExperimentalMediaGetResponse]("experimental.media.get", h))
	huma.Register(api, ExperimentalSkillFileOp, wrap[ExperimentalSkillFileRequest, ExperimentalSkillFileResponse]("experimental.skill.file", h))
}

// ExperimentalJobCancelRequest is the request for POST /api/experimental/job/{id}/cancel.
type ExperimentalJobCancelRequest struct {
	ID string `path:"id" required:"true"`
}

// ExperimentalJobCancelResponse is the empty experimental.job.cancel response.
type ExperimentalJobCancelResponse struct{}

var ExperimentalJobCancelOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/experimental/job/{id}/cancel",
	OperationID: "experimental.job.cancel",
	Summary:     "Cancel background job",
	Tags:        []string{"experimental"},
}

// ExperimentalJobListRequest is the request for GET /api/experimental/job.
type ExperimentalJobListRequest struct {
	SessionID   SessionID `query:"sessionID"`
	Kind        JobKind   `query:"kind"`
	Status      JobStatus `query:"status"`
	Descendants string    `query:"descendants"`
}

// ExperimentalJobListResponse is the 200 response for experimental.job.list.
type ExperimentalJobListResponse struct {
	Body ExperimentalJobListResponseBody
}

var ExperimentalJobListOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/experimental/job",
	OperationID: "experimental.job.list",
	Summary:     "List background jobs",
	Tags:        []string{"experimental"},
}

// ExperimentalMediaGetRequest is the request for GET /api/experimental/media/{hash}.
type ExperimentalMediaGetRequest struct {
	Hash MediaHash `path:"hash" required:"true"`
}

// ExperimentalMediaGetResponse streams the 200 response for experimental.media.get as application/octet-stream.
// Body writes the response; huma streams whatever it writes.
type ExperimentalMediaGetResponse struct {
	Body func(huma.Context)
}

var ExperimentalMediaGetOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/experimental/media/{hash}",
	OperationID: "experimental.media.get",
	Summary:     "Read media blob",
	Responses:   fileResponses(),
	Tags:        []string{"experimental"},
}

// ExperimentalSkillFileRequest is the request for GET /api/experimental/skill/{skillID}/file.
type ExperimentalSkillFileRequest struct {
	SkillID           SkillID `path:"skillID" required:"true"`
	Path              string  `query:"path" required:"true"`
	LocationDirectory string  `query:"location[directory]"`
}

// ExperimentalSkillFileResponse streams the 200 response for experimental.skill.file as application/octet-stream.
// Body writes the response; huma streams whatever it writes.
type ExperimentalSkillFileResponse struct {
	Body func(huma.Context)
}

var ExperimentalSkillFileOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/experimental/skill/{skillID}/file",
	OperationID: "experimental.skill.file",
	Summary:     "Read skill file",
	Responses:   fileResponses(),
	Tags:        []string{"experimental"},
}
