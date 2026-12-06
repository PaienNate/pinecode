package contract

import (
	"reflect"

	"github.com/danielgtaylor/huma/v2"
)

type SessionGoal struct {
	ID        string `json:"id"`
	Objective string `json:"objective"`
	Status    string `json:"status" enum:"active,paused,complete"`
	Reason    string `json:"reason,omitempty"`
	Rounds    int    `json:"rounds"`
	MaxRounds int    `json:"maxRounds"`
	Stalls    int    `json:"stalls"`
	Boot      string `json:"boot"`
	UpdatedAt int64  `json:"updatedAt"`
}
type SessionGoalRequest struct {
	SessionID SessionID `path:"sessionID" required:"true"`
}
type SessionGoalUpdateBody struct {
	Action string `json:"action" enum:"pause,resume,clear"`
}
type SessionGoalUpdateRequest struct {
	SessionID SessionID `path:"sessionID" required:"true"`
	Body      SessionGoalUpdateBody
}
type SessionGoalResponseBody struct {
	Data *SessionGoal `json:"data"`
}

func (SessionGoalResponseBody) Schema(r huma.Registry) *huma.Schema {
	return &huma.Schema{Type: "object", Required: []string{"data"}, Properties: map[string]*huma.Schema{"data": {AnyOf: []*huma.Schema{r.Schema(reflect.TypeOf(SessionGoal{}), true, ""), {Type: "null"}}}}}
}

type SessionGoalResponse struct{ Body SessionGoalResponseBody }

func registerSessionGoal(api huma.API, h Handler) {
	const path = "/api/session/{sessionID}/goal"
	op := func(method, id, summary string) huma.Operation {
		return huma.Operation{Method: method, Path: path, OperationID: id, Summary: summary, Tags: []string{"session"}}
	}
	huma.Register(api, op("GET", "session.goal.get", "Read session goal"), wrap[SessionGoalRequest, SessionGoalResponse]("session.goal.get", h))
	huma.Register(api, op("PATCH", "session.goal.update", "Update session goal"), wrap[SessionGoalUpdateRequest, SessionGoalResponse]("session.goal.update", h))
	huma.Register(api, op("DELETE", "session.goal.remove", "Remove session goal"), wrap[SessionGoalRequest, SessionGoalResponse]("session.goal.remove", h))
}
