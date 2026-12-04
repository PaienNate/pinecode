// These types are the wire contract the web UI expects, and this package is the
// authority the TypeScript client is generated from: the UI is built out of what
// this package serves. Field names, optionality and shapes must match the
// frontend exactly, because it deserialises them without a schema check: a
// renamed field fails silently in the browser.

package contract

import (
	"github.com/danielgtaylor/huma/v2"
	"net/http"
)

// RegisterSkill mounts the skill operations. Every handler goes through the
// dispatcher, so an operation that is not implemented yet still answers with
// a valid, empty body instead of a 404 the UI cannot render.
func RegisterSkill(api huma.API, h Handler) {
	huma.Register(api, SkillListOp, wrap[SkillListRequest, SkillListResponse]("skill.list", h))
}

// SkillListRequest is the request for GET /api/skill.
type SkillListRequest struct {
	LocationDirectory string `query:"location[directory]"`
}

// SkillListResponse is the 200 response for skill.list.
type SkillListResponse struct {
	Body SkillListResponseBody
}

var SkillListOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/skill",
	OperationID: "skill.list",
	Summary:     "List skills",
	Tags:        []string{"skill"},
}
