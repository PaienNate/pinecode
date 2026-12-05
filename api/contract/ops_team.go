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

// RegisterTeam mounts the cadre-team operations. Every handler goes through the
// dispatcher, so an operation that is not implemented yet still answers with a
// valid, empty body instead of a 404 the UI cannot render.
func RegisterTeam(api huma.API, h Handler) {
	huma.Register(api, TeamListOp, wrap[TeamListRequest, TeamListResponse]("team.list", h))
	huma.Register(api, TeamSaveOp, wrap[TeamSaveRequest, TeamSaveResponse]("team.save", h))
	huma.Register(api, TeamDeleteOp, wrap[TeamDeleteRequest, TeamDeleteResponse]("team.delete", h))
	huma.Register(api, SessionTeamSetOp, wrap[SessionTeamSetRequest, SessionTeamSetResponse]("session.team.set", h))
}

// TeamMemberInfo is one seat of a group, with the two numbers a reader decides
// with: what the seat can actually hold, and what it costs.
type TeamMemberInfo struct {
	TimeoutSeconds int `json:"timeout_seconds,omitempty"`
	// Model is the model reference, "provider/model".
	Model string `json:"model"`

	// ContextWindow is the window the provider reports (or the configured
	// override). 0 when nobody knows it, which is a real answer for a local
	// endpoint that never reports one.
	WindowEstimated       bool  `json:"window_estimated,omitempty"`
	ContextWindow         int64 `json:"context_window,omitempty"`
	ContextWindowOverride int   `json:"context_window_override,omitempty"`

	// NetTokens is what the seat can actually hold once the system prompt, the
	// tool schemas and the output reserve are taken out. It is an estimate, not
	// a measurement, and it is the number work is split against.
	NetTokens int64 `json:"net_tokens"`

	// PriceInput is the list price per million input tokens. Omitted for a model
	// the catalog does not price — a local one costs nothing per token.
	PriceInput *float64 `json:"price_input,omitempty"`
}

// TeamScopeInfo is what a group may know about: skills and MCP tools.
type TeamScopeInfo struct {
	Skills []string `json:"skills"`
	MCP    []string `json:"mcp"`
}

// TeamGroupInfo is one group of a team. Leadership holds exactly one member
// today and deputies later; staff holds the one-shot members. Both use the same
// shape so the two panes of the settings page are built by the same code.
type TeamGroupInfo struct {
	Members []TeamMemberInfo `json:"members"`
	Scope   TeamScopeInfo    `json:"scope"`
}

// TeamInfo is one cadre team.
type TeamInfo struct {
	Name       string        `json:"name"`
	Leadership TeamGroupInfo `json:"leadership"`
	Staff      TeamGroupInfo `json:"staff"`
}

// TeamListRequest is the request for GET /api/team.
type TeamListRequest struct{}

// TeamListResponseBody is the payload of team.list.
type TeamListResponseBody struct {
	Data []TeamInfo `json:"data"`
}

// TeamListResponse is the 200 response for team.list.
type TeamListResponse struct {
	Body TeamListResponseBody
}

var TeamListOp = huma.Operation{
	Method:      http.MethodGet,
	Path:        "/api/team",
	OperationID: "team.list",
	Summary:     "List cadre teams",
	Tags:        []string{"team"},
}

// TeamSaveMember contains configured values only. Zero uses the automatic window.
//
// The windows, prices and net figures are computed from the model catalog on the
// way out. Accepting them on the way in would let a stale page write a budget the
// server cannot verify, and requiring them would make every save fail with a
// validation error about a field the form never collected.
type TeamSaveMember struct {
	TimeoutSeconds        int    `json:"timeout_seconds,omitempty" minimum:"0" maximum:"86400"`
	Model                 string `json:"model"`
	ContextWindowOverride int    `json:"context_window_override,omitempty" minimum:"0" maximum:"2147483647"`
}

// TeamSaveScope is one group's clearance as a save submits it.
type TeamSaveScope struct {
	Skills []string `json:"skills"`
	MCP    []string `json:"mcp"`
}

// TeamSaveGroup is one group as a save submits it.
type TeamSaveGroup struct {
	Members []TeamSaveMember `json:"members"`
	Scope   TeamSaveScope    `json:"scope"`
}

// TeamSaveTeam is a whole team as a save submits it.
type TeamSaveTeam struct {
	Name       string        `json:"name"`
	Leadership TeamSaveGroup `json:"leadership"`
	Staff      TeamSaveGroup `json:"staff"`
}

// TeamSaveRequestBody is the request body of team.save.
type TeamSaveRequestBody struct {
	Team TeamSaveTeam `json:"team"`
}

// TeamSaveRequest is the request for POST /api/team.
type TeamSaveRequest struct {
	LocationDirectory string `query:"location[directory]"`
	Body              TeamSaveRequestBody
}

// TeamWarningInfo is one reference a team makes that the server cannot resolve
// right now.
type TeamWarningInfo struct {
	Team   string `json:"team"`
	Field  string `json:"field"`
	Detail string `json:"detail"`
}

// TeamSaveResponseBody is the payload of team.save: the warnings that did not
// stop the save. A reference to a model or a skill is refused outright, so a
// warning here is always about an MCP server that is not connected at the moment.
type TeamSaveResponseBody struct {
	Warnings []TeamWarningInfo `json:"warnings"`
}

// TeamSaveResponse is the 200 response for team.save.
type TeamSaveResponse struct {
	Body TeamSaveResponseBody
}

var TeamSaveOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/team",
	OperationID: "team.save",
	Summary:     "Save a cadre team",
	Tags:        []string{"team"},
}

// TeamDeleteRequest is the request for DELETE /api/team/{name}.
type TeamDeleteRequest struct {
	Name string `path:"name" required:"true"`
}

// TeamDeleteResponse is the empty team.delete response.
type TeamDeleteResponse struct{}

var TeamDeleteOp = huma.Operation{
	Method:      http.MethodDelete,
	Path:        "/api/team/{name}",
	OperationID: "team.delete",
	Summary:     "Delete a cadre team",
	Tags:        []string{"team"},
}

// SessionTeamSetRequestBody is the request body of session.team.set: the team a
// session runs on from its next turn.
type SessionTeamSetRequestBody struct {
	// Team is the team's name. Empty hands the session back to a single model.
	Team string `json:"team"`
}

// SessionTeamSetRequest is the request for POST /api/session/{sessionID}/team.
type SessionTeamSetRequest struct {
	SessionID SessionID `path:"sessionID" required:"true"`
	Body      SessionTeamSetRequestBody
}

// SessionTeamSetResponse is the empty session.team.set response.
type SessionTeamSetResponse struct{}

var SessionTeamSetOp = huma.Operation{
	Method:      http.MethodPost,
	Path:        "/api/session/{sessionID}/team",
	OperationID: "session.team.set",
	Summary:     "Run a session on a cadre team",
	Tags:        []string{"team", "session"},
}
