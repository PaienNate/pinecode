// Transparent per-user key-value storage for Web UI state.
//
// Like every ops file in this package, these Go types are the single source of
// truth used to generate ui/openapi.huma.json and the TypeScript client.

package contract

import (
	"net/http"

	"github.com/danielgtaylor/huma/v2"
)

// RegisterKV mounts the UI KV operations.
func RegisterKV(api huma.API, h Handler) {
	huma.Register(api, KVListOp, wrap[KVListRequest, KVListResponse]("kv.list", h))
	huma.Register(api, KVSetOp, wrap[KVSetRequest, KVSetResponse]("kv.set", h))
	huma.Register(api, KVDeleteOp, wrap[KVDeleteRequest, KVDeleteResponse]("kv.delete", h))
}

// KVItem is one stored UI state entry.
type KVItem struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// KVListRequest is the request for GET /api/kv/items.
type KVListRequest struct {
	Prefix string `query:"prefix"`
	Cursor string `query:"cursor"`
	Limit  string `query:"limit"`
}

// KVListResponseCursor is the pagination cursor of kv.list.
type KVListResponseCursor struct {
	Next *string `json:"next,omitempty"`
}

// KVListResponseBody is the 200 body of kv.list.
type KVListResponseBody struct {
	Cursor KVListResponseCursor `json:"cursor"`
	Data   []KVItem             `json:"data"`
	// Scope identifies the owner namespace (user id, or "local" in no-auth mode).
	Scope string `json:"scope"`
}

// KVListResponse is the 200 response for kv.list.
type KVListResponse struct {
	Body KVListResponseBody
}

var KVListOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/kv/items",
	OperationID: "kv.list",
	Summary:     "List UI key-value state",
	Tags:        []string{"kv"},
}

// KVSetItem is one key/value pair written by kv.set.
type KVSetItem struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// KVSetRequestBody is the JSON body of kv.set.
type KVSetRequestBody struct {
	Items []KVSetItem `json:"items"`
}

// KVSetRequest is the request for PUT /api/kv/items.
type KVSetRequest struct {
	Body KVSetRequestBody
}

// KVSetResult is the payload of kv.set.
type KVSetResult struct {
	Written int `json:"written"`
}

// KVSetResponseBody is the 200 body of kv.set.
type KVSetResponseBody struct {
	Data KVSetResult `json:"data"`
}

// KVSetResponse is the 200 response for kv.set.
type KVSetResponse struct {
	Body KVSetResponseBody
}

var KVSetOp = huma.Operation{
	Method:      http.MethodPut,
	Path:        "/api/kv/items",
	OperationID: "kv.set",
	Summary:     "Write UI key-value state",
	Tags:        []string{"kv"},
}

// KVDeleteRequestBody is the JSON body of kv.delete.
type KVDeleteRequestBody struct {
	Keys []string `json:"keys"`
}

// KVDeleteRequest is the request for POST /api/kv/items/delete.
type KVDeleteRequest struct {
	Body KVDeleteRequestBody
}

// KVDeleteResult is the payload of kv.delete.
type KVDeleteResult struct {
	Deleted int `json:"deleted"`
}

// KVDeleteResponseBody is the 200 body of kv.delete.
type KVDeleteResponseBody struct {
	Data KVDeleteResult `json:"data"`
}

// KVDeleteResponse is the 200 response for kv.delete.
type KVDeleteResponse struct {
	Body KVDeleteResponseBody
}

var KVDeleteOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/kv/items/delete",
	OperationID: "kv.delete",
	Summary:     "Delete UI key-value state",
	Tags:        []string{"kv"},
}
