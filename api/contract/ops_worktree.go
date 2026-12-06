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

// RegisterWorktree mounts the worktree operations. Every handler goes through the
// dispatcher, so an operation that is not implemented yet still answers with
// a valid, empty body instead of a 404 the UI cannot render.
func RegisterWorktree(api huma.API, h Handler) {
	huma.Register(api, WorktreeCreateOp, wrap[WorktreeCreateRequest, WorktreeCreateResponse]("worktree.create", h))
	huma.Register(api, WorktreeListOp, wrap[WorktreeListRequest, WorktreeListResponse]("worktree.list", h))
	huma.Register(api, WorktreeRefreshOp, wrap[WorktreeRefreshRequest, WorktreeRefreshResponse]("worktree.refresh", h))
	huma.Register(api, WorktreeRemoveOp, wrap[WorktreeRemoveRequest, WorktreeRemoveResponse]("worktree.remove", h))
}

// WorktreeCreateRequest is the request for POST /api/worktree.
type WorktreeCreateRequest struct {
	Body WorktreeCreateInput
}

// WorktreeCreateResponseBody is the 200 body of worktree.create.
type WorktreeCreateResponseBody = WorktreeInfo

// WorktreeCreateResponse is the 200 response for worktree.create.
type WorktreeCreateResponse struct {
	Body WorktreeCreateResponseBody
}

var WorktreeCreateOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/worktree",
	OperationID: "worktree.create",
	Summary:     "Create worktree",
	Tags:        []string{"worktree"},
}

// WorktreeListRequest is the request for GET /api/worktree.
type WorktreeListRequest struct {
	ProjectID ProjectID `query:"projectID"`
}

// WorktreeListResponseBody is the 200 body of worktree.list.
type WorktreeListResponseBody = WorktreeList

// WorktreeListResponse is the 200 response for worktree.list.
type WorktreeListResponse struct {
	Body WorktreeListResponseBody
}

var WorktreeListOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/worktree",
	OperationID: "worktree.list",
	Summary:     "List worktrees",
	Tags:        []string{"worktree"},
}

// WorktreeRefreshRequestBody is the request body of worktree.refresh.
type WorktreeRefreshRequestBody struct {
	ProjectID ProjectID `json:"projectID"`
}

// WorktreeRefreshRequest is the request for POST /api/worktree/refresh.
type WorktreeRefreshRequest struct {
	Body WorktreeRefreshRequestBody
}

// WorktreeRefreshResponse is the empty worktree.refresh response.
type WorktreeRefreshResponse struct{}

var WorktreeRefreshOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/worktree/refresh",
	OperationID: "worktree.refresh",
	Summary:     "Refresh worktrees",
	Tags:        []string{"worktree"},
}

// WorktreeRemoveRequest is the request for DELETE /api/worktree.
type WorktreeRemoveRequest struct {
	Body WorktreeRemoveInput
}

// WorktreeRemoveResponse is the empty worktree.remove response.
type WorktreeRemoveResponse struct{}

var WorktreeRemoveOp = huma.Operation{
	Method:      http.MethodDelete,
	Path:        "/api/worktree",
	OperationID: "worktree.remove",
	Summary:     "Remove worktree",
	Tags:        []string{"worktree"},
}
