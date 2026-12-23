package model

// These two tables are the machine-local half of MCP configuration: what a
// workspace switched off, and which declarations it approved.
//
// The declarations themselves are not here. They live in mcp.json beside the
// checkout, because a repository has to carry the command it wants to run and a
// reader has to be able to review it in a diff. What a workspace switched off is
// the opposite of repository content: it is a preference of this machine, and
// putting it in the checkout would let the checkout decide it.

// MCPServerStateModel is one workspace's per-tool switches for one declared server.
type MCPServerStateModel struct {
	// WorkspaceID is the workspace the switches belong to (see mcp.WorkspaceKey).
	WorkspaceID string `gorm:"column:workspace_id;type:text;primaryKey"`
	// Server is the declaration's name.
	Server string `gorm:"column:server;type:text;primaryKey"`

	// Disabled is the legacy workspace-scoped enabled switch. New writes keep it
	// false; MigrateMCPLegacyDisabled writes true values back into the owning
	// declaration file and clears them once.
	Disabled bool `gorm:"column:disabled;not null;default:false"`
	// DisabledTools is a JSON array of the tool names the model may not see. It
	// is text rather than a join table because it is read whole, every time.
	DisabledTools string `gorm:"column:disabled_tools;type:text"`

	TimeUpdated int64 `gorm:"column:time_updated;not null"`
}

// TableName keeps the table named after what it holds.
func (MCPServerStateModel) TableName() string { return "mcp_server_state" }
