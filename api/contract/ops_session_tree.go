package contract

import "github.com/danielgtaylor/huma/v2"

type SessionTreeRequest struct {
	SessionID SessionID `path:"sessionID"`
}
type TreeNode struct {
	ID        string `json:"id"`
	ParentID  string `json:"parentID"`
	Kind      string `json:"kind"`
	Preview   string `json:"preview"`
	MessageID string `json:"messageID,omitempty"`
}
type SessionTreeBody struct {
	LeafID string     `json:"leafID"`
	Nodes  []TreeNode `json:"nodes"`
}
type SessionTreeResponse struct{ Body SessionTreeBody }
type SessionTreeSelectBody struct {
	EntryID      string `json:"entryID"`
	ExpectedLeaf string `json:"expectedLeaf"`
}
type SessionTreeSelectRequest struct {
	SessionID SessionID `path:"sessionID"`
	Body      SessionTreeSelectBody
}
type SessionTreeSelectResponse struct{}

func registerSessionTree(api huma.API, h Handler) {
	const path = "/api/session/{sessionID}/tree"
	huma.Register(api, huma.Operation{Method: "GET", Path: path, OperationID: "session.tree.get", Summary: "List session history branches", Tags: []string{"session"}}, wrap[SessionTreeRequest, SessionTreeResponse]("session.tree.get", h))
	huma.Register(api, huma.Operation{Method: "POST", Path: path, OperationID: "session.tree.select", Summary: "Select a session history node", Tags: []string{"session"}}, wrap[SessionTreeSelectRequest, SessionTreeSelectResponse]("session.tree.select", h))
}
