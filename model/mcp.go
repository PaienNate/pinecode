package model

// These two tables are the machine-local half of MCP configuration: what a
// workspace switched off, and which declarations it approved.
//
// The declarations themselves are not here. They live in mcp.json beside the
// checkout, because a repository has to carry the command it wants to run and a
// reader has to be able to review it in a diff. What a workspace switched off is
// the opposite of repository content: it is a preference of this machine, and
// putting it in the checkout would let the checkout decide it.

// MCPServerStateModel is one workspace's switches for one declared server.
type MCPServerStateModel struct {
	// WorkspaceID is the workspace the switches belong to (see mcp.WorkspaceKey).
	WorkspaceID string `gorm:"column:workspace_id;type:text;primaryKey"`
	// Server is the declaration's name.
	Server string `gorm:"column:server;type:text;primaryKey"`

	// Disabled keeps the server cold without touching its declaration.
	Disabled bool `gorm:"column:disabled;not null;default:false"`
	// DisabledTools is a JSON array of the tool names the model may not see. It
	// is text rather than a join table because it is read whole, every time.
	DisabledTools string `gorm:"column:disabled_tools;type:text"`

	TimeUpdated int64 `gorm:"column:time_updated;not null"`
}

// TableName keeps the table named after what it holds.
func (MCPServerStateModel) TableName() string { return "mcp_server_state" }

// MCPTrustModel is one workspace's approval of one exact declaration.
//
// The value approved is a fingerprint, not a boolean: a boolean would survive an
// edit to the command it once approved.
type MCPTrustModel struct {
	WorkspaceID string `gorm:"column:workspace_id;type:text;primaryKey"`
	Server      string `gorm:"column:server;type:text;primaryKey"`

	// Fingerprint is what was approved (see mcp.Declaration.Fingerprint).
	Fingerprint string `gorm:"column:fingerprint;type:text;not null"`

	TimeCreated int64 `gorm:"column:time_created;not null"`
}

// TableName keeps the table named after what it holds.
func (MCPTrustModel) TableName() string { return "mcp_trust" }
