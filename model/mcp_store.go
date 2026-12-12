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
// is the one implementation of it. That split is what keeps a protocol package
// free of a storage dependency and the storage free of protocol knowledge.
type MCPStore struct{}

// NewMCPStore builds the store over the process database.
func NewMCPStore() mcp.Store { return MCPStore{} }

// stateColumns are the columns an upsert on a switch may replace.
var stateColumns = []clause.Column{{Name: "workspace_id"}, {Name: "server"}}

// ServerState returns every stored switch of one workspace.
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
			Disabled:      row.Disabled,
			DisabledTools: decodeTools(row.DisabledTools),
		}
	}
	return out, nil
}

// SetServerDisabled persists one server's switch.
//
// Only the column being set is updated, so switching a server off does not clear
// the tools the reader had already trimmed.
func (MCPStore) SetServerDisabled(workspace, server string, disabled bool) error {
	handle := GetDB()
	if handle == nil {
		return nil
	}

	row := MCPServerStateModel{
		WorkspaceID: workspace,
		Server:      server,
		Disabled:    disabled,
		TimeUpdated: time.Now().UnixMilli(),
	}

	return handle.Clauses(clause.OnConflict{
		Columns:   stateColumns,
		DoUpdates: clause.AssignmentColumns([]string{"disabled", "time_updated"}),
	}).Create(&row).Error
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

// Approved reports whether this workspace approved exactly this declaration.
func (MCPStore) Approved(workspace, server, fingerprint string) bool {
	handle := GetReadDB()
	if handle == nil || fingerprint == "" {
		return false
	}

	var row MCPTrustModel
	if err := handle.Where("workspace_id = ? AND server = ?", workspace, server).Take(&row).Error; err != nil {
		return false
	}
	return row.Fingerprint == fingerprint
}

// Approve records one declaration as approved in one workspace.
func (MCPStore) Approve(workspace, server, fingerprint string) error {
	handle := GetDB()
	if handle == nil {
		return nil
	}

	row := MCPTrustModel{
		WorkspaceID: workspace,
		Server:      server,
		Fingerprint: fingerprint,
		TimeCreated: time.Now().UnixMilli(),
	}

	return handle.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "workspace_id"}, {Name: "server"}},
		DoUpdates: clause.AssignmentColumns([]string{"fingerprint", "time_created"}),
	}).Create(&row).Error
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
//
// A corrupted list must not make a server unusable: showing every tool is the
// recoverable direction, whereas failing the read would take the whole page down.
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
