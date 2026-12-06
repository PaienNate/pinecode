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

// RegisterVcs mounts the vcs operations. Every handler goes through the
// dispatcher, so an operation that is not implemented yet still answers with
// a valid, empty body instead of a 404 the UI cannot render.
func RegisterVcs(api huma.API, h Handler) {
	huma.Register(api, VcsBranchListOp, wrap[VcsBranchListRequest, VcsBranchListResponse]("vcs.branch.list", h))
	huma.Register(api, VcsDiffOp, wrap[VcsDiffRequest, VcsDiffResponse]("vcs.diff", h))
	huma.Register(api, VcsGetOp, wrap[VcsGetRequest, VcsGetResponse]("vcs.get", h))
	huma.Register(api, VcsInitOp, wrap[VcsInitRequest, VcsInitResponse]("vcs.init", h))
	huma.Register(api, VcsStatusOp, wrap[VcsStatusRequest, VcsStatusResponse]("vcs.status", h))
}

// VcsBranchListRequest is the request for GET /api/vcs/branch.
type VcsBranchListRequest struct {
	LocationDirectory string `query:"location[directory]"`
	Search            string `query:"search"`
	Limit             string `query:"limit"`
}

// VcsBranchListResponse is the 200 response for vcs.branch.list.
type VcsBranchListResponse struct {
	Body VcsBranchListResponseBody
}

var VcsBranchListOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/vcs/branch",
	OperationID: "vcs.branch.list",
	Summary:     "VCS branches",
	Tags:        []string{"vcs"},
}

// VcsDiffRequest is the request for GET /api/vcs/diff.
type VcsDiffRequest struct {
	LocationDirectory string       `query:"location[directory]"`
	Mode              VcsMode      `query:"mode"`
	Base              string       `query:"base"`
	Context           string       `query:"context"`
	Untracked         VcsUntracked `query:"untracked"`
}

// VcsDiffResponse is the 200 response for vcs.diff.
type VcsDiffResponse struct {
	Body VcsDiffResponseBody
}

var VcsDiffOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/vcs/diff",
	OperationID: "vcs.diff",
	Summary:     "VCS diff",
	Tags:        []string{"vcs"},
}

// VcsGetRequest is the request for GET /api/vcs.
type VcsGetRequest struct {
	LocationDirectory string `query:"location[directory]"`
}

// VcsGetResponse is the 200 response for vcs.get.
type VcsGetResponse struct {
	Body VcsGetResponseBody
}

var VcsGetOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/vcs",
	OperationID: "vcs.get",
	Summary:     "VCS info",
	Tags:        []string{"vcs"},
}

// VcsInitRequest is the request for POST /api/vcs/init.
type VcsInitRequest struct {
	LocationDirectory string `query:"location[directory]"`
	Provider          string `query:"provider"`
}

// VcsInitResponse is the empty vcs.init response.
type VcsInitResponse struct{}

var VcsInitOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/vcs/init",
	OperationID: "vcs.init",
	Summary:     "Initialize VCS repository",
	Tags:        []string{"vcs"},
}

// VcsStatusRequest is the request for GET /api/vcs/status.
type VcsStatusRequest struct {
	LocationDirectory string `query:"location[directory]"`
}

// VcsStatusResponse is the 200 response for vcs.status.
type VcsStatusResponse struct {
	Body VcsStatusResponseBody
}

var VcsStatusOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/vcs/status",
	OperationID: "vcs.status",
	Summary:     "VCS status",
	Tags:        []string{"vcs"},
}
