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

// RegisterProject mounts the project operations. Every handler goes through the
// dispatcher, so an operation that is not implemented yet still answers with
// a valid, empty body instead of a 404 the UI cannot render.
func RegisterProject(api huma.API, h Handler) {
	huma.Register(api, ProjectListOp, wrap[ProjectListRequest, ProjectListResponse]("project.list", h))
	huma.Register(api, ProjectUpdateOp, wrap[ProjectUpdateRequest, ProjectUpdateResponse]("project.update", h))
}

// ProjectListRequest is the request for GET /api/project.
type ProjectListRequest struct {
	Archived string `query:"archived"`
}

// ProjectListResponseBody is the 200 body of project.list.
type ProjectListResponseBody = []Project

// ProjectListResponse is the 200 response for project.list.
type ProjectListResponse struct {
	Body ProjectListResponseBody
}

var ProjectListOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/project",
	OperationID: "project.list",
	Summary:     "List projects",
	Tags:        []string{"project"},
}

// ProjectUpdateRequestBody is the request body of project.update.
type ProjectUpdateRequestBody struct {
	Canonical *AbsolutePath    `json:"canonical,omitempty"`
	Commands  *ProjectCommands `json:"commands,omitempty"`
	Icon      *ProjectIcon     `json:"icon,omitempty"`
	Name      *string          `json:"name,omitempty"`
}

// ProjectUpdateRequest is the request for PATCH /api/project/{projectID}.
type ProjectUpdateRequest struct {
	ProjectID ProjectID `path:"projectID" required:"true"`
	Body      ProjectUpdateRequestBody
}

// ProjectUpdateResponseBody is the 200 body of project.update.
type ProjectUpdateResponseBody = Project

// ProjectUpdateResponse is the 200 response for project.update.
type ProjectUpdateResponse struct {
	Body ProjectUpdateResponseBody
}

var ProjectUpdateOp = huma.Operation{
	Method:      http.MethodPatch,
	Path:        "/api/project/{projectID}",
	OperationID: "project.update",
	Summary:     "Update project",
	Tags:        []string{"project"},
}
