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

// RegisterSkill mounts the skill operations. Every handler goes through the
// dispatcher, so an operation that is not implemented yet still answers with
// a valid, empty body instead of a 404 the UI cannot render.
func RegisterSkill(api huma.API, h Handler) {
	huma.Register(api, SkillListOp, wrap[SkillListRequest, SkillListResponse]("skill.list", h))
	huma.Register(api, SkillGetOp, wrap[SkillGetRequest, SkillGetResponse]("skill.get", h))
	huma.Register(api, SkillEnableOp, wrap[SkillEnableRequest, SkillEnableResponse]("skill.enable", h))
	huma.Register(api, SkillDisableOp, wrap[SkillDisableRequest, SkillDisableResponse]("skill.disable", h))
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

// SkillGetRequest is the request for GET /api/skill/{name}.
type SkillGetRequest struct {
	Name              SkillName `path:"name" required:"true"`
	LocationDirectory string    `query:"location[directory]"`
}

// SkillGetResponse is the 200 response for skill.get.
type SkillGetResponse struct {
	Body SkillGetResponseBody
}

var SkillGetOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/skill/{name}",
	OperationID: "skill.get",
	Summary:     "Read a skill",
	Tags:        []string{"skill"},
}

// SkillEnableRequest is the request for POST /api/skill/{name}/enable.
type SkillEnableRequest struct {
	Name              SkillName `path:"name" required:"true"`
	LocationDirectory string    `query:"location[directory]"`
}

// SkillEnableResponse is the empty skill.enable response.
type SkillEnableResponse struct{}

var SkillEnableOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/skill/{name}/enable",
	OperationID: "skill.enable",
	Summary:     "Enable a skill",
	Tags:        []string{"skill"},
}

// SkillDisableRequest is the request for POST /api/skill/{name}/disable.
type SkillDisableRequest struct {
	Name              SkillName `path:"name" required:"true"`
	LocationDirectory string    `query:"location[directory]"`
}

// SkillDisableResponse is the empty skill.disable response.
type SkillDisableResponse struct{}

var SkillDisableOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/skill/{name}/disable",
	OperationID: "skill.disable",
	Summary:     "Disable a skill",
	Tags:        []string{"skill"},
}
