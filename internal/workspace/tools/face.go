package tools

import (
	"auth/internal/workspace/tooling"
)

// Face is the tool face one role is offered.
//
// The two zero values mean different things and the difference is the whole
// point of this type: a nil Tools is "everything this deployment has", while a
// non-nil Tools is "exactly these, nothing else". That is why an ordinary
// session passes Face{} and a role passes a list it can read in the source.
type Face struct {
	// Tools is the exact built-in tool names to offer; nil offers every one.
	// An empty (non-nil) slice offers none, which is a legitimate answer for a
	// role that may only delegate.
	Tools []string

	// MCP is the MCP tools to add, matched on the (server, tool) pair a server
	// declares. It is only read when Tools is non-nil: an unrestricted face
	// already receives every MCP tool of the workspace.
	MCP []tooling.Pick

	// WebSearch is the configured built-in; nil keeps it out of the tool registry.
	WebSearch *tooling.Tool
}
