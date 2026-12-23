package model

import (
	"encoding/json"
	"time"

	"gorm.io/gorm/clause"

	"auth/internal/workspace/mcp"
)

// MCPStore answers the MCP package's questions about machine-local state.
//
// The MCP package declares the interface and knows nothing about databases; this
// is the one implementation of it.
type MCPStore struct{}

// NewMCPStore builds the store over the process database.
func NewMCPStore() mcp.Store { return MCPStore{} }

// stateColumns are the columns an upsert on a switch may replace.
var stateColumns = []clause.Column{{Name: "workspace_id"}, {Name: "server"}}

// ServerState returns every stored per-tool preference of one workspace.
func (MCPStore) ServerState(workspace string) (map[string]mcp.ServerState, error) {
	handle := GetReadDB()
	if handle == nil {
		return map[string]mcp.ServerState{}, nil
	}

	var rows []MCPServerStateModel
	if err := handle.Where("workspace_id = ?", workspace).Find(&rows).Error; err != nil {
		return nil, err
	}

	out := make(map[string]mcp.ServerState, len(rows))
	for _, row := range rows {
		out[row.Server] = mcp.ServerState{
			DisabledTools: decodeTools(row.DisabledTools),
		}
	}
	return out, nil
}

// SetDisabledTools persists the tools of one server the model may not see.
func (MCPStore) SetDisabledTools(workspace, server string, tools []string) error {
	handle := GetDB()
	if handle == nil {
		return nil
	}

	encoded, err := encodeTools(tools)
	if err != nil {
		return err
	}

	row := MCPServerStateModel{
		WorkspaceID:   workspace,
		Server:        server,
		DisabledTools: encoded,
		TimeUpdated:   time.Now().UnixMilli(),
	}

	return handle.Clauses(clause.OnConflict{
		Columns:   stateColumns,
		DoUpdates: clause.AssignmentColumns([]string{"disabled_tools", "time_updated"}),
	}).Create(&row).Error
}

// MigrateMCPLegacyDisabled moves the old workspace-scoped enabled/disabled
// switch back into the declaration file that owns it, once per boot. Rows whose
// legacy switch is off are written back as `disabled: true` in the project or
// global mcp.json, then the legacy column is cleared so a later start is a no-op.
func MigrateMCPLegacyDisabled(home string) (int, error) {
	handle := GetDB()
	if handle == nil || home == "" {
		return 0, nil
	}

	var rows []MCPServerStateModel
	if err := handle.Where("disabled = ?", true).Find(&rows).Error; err != nil {
		return 0, err
	}
	migrated := 0
	for _, row := range rows {
		applied, err := mcp.MigrateLegacyDisabled(home, row.WorkspaceID, row.Server)
		if err != nil {
			return migrated, err
		}
		if applied {
			migrated++
		}
		if err := handle.Model(&MCPServerStateModel{}).
			Where("workspace_id = ? AND server = ?", row.WorkspaceID, row.Server).
			Update("disabled", false).Error; err != nil {
			return migrated, err
		}
	}
	return migrated, nil
}

// encodeTools writes a tool list as JSON, treating empty as empty.
func encodeTools(tools []string) (string, error) {
	if len(tools) == 0 {
		return "", nil
	}
	encoded, err := json.Marshal(tools)
	if err != nil {
		return "", err
	}
	return string(encoded), nil
}

// decodeTools reads a tool list, treating anything unreadable as none.
func decodeTools(raw string) []string {
	if raw == "" {
		return nil
	}
	var tools []string
	if err := json.Unmarshal([]byte(raw), &tools); err != nil {
		return nil
	}
	return tools
}
