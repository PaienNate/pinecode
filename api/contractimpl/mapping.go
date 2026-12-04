package contractimpl

import (
	"encoding/json"

	"auth/api/contract"
	"auth/model"
)

// projectDTO mirrors a stored project row onto the contract's Project.
func projectDTO(row model.ProjectModel) contract.Project {
	out := contract.Project{
		ID:        contract.ProjectID(row.ID),
		Canonical: contract.AbsolutePath(row.Worktree),
		Sandboxes: []string{},
		Time: contract.ProjectTime{
			Created: row.TimeCreated,
			Updated: row.TimeUpdated,
			Active:  row.TimeActive,
		},
	}

	if row.Name != "" {
		name := row.Name
		out.Name = &name
	}
	if row.Vcs != "" {
		vcs := contract.ProjectVcs(row.Vcs)
		out.VCS = &vcs
	}
	if row.IconURL != "" || row.IconURLOverride != "" || row.IconColor != "" {
		icon := &contract.ProjectIcon{}
		if row.IconURL != "" {
			value := row.IconURL
			icon.URL = &value
		}
		if row.IconURLOverride != "" {
			value := row.IconURLOverride
			icon.Override = &value
		}
		if row.IconColor != "" {
			value := row.IconColor
			icon.Color = &value
		}
		out.Icon = icon
	}
	if row.Commands != "" {
		var commands struct {
			Start string `json:"start"`
		}
		if json.Unmarshal([]byte(row.Commands), &commands) == nil && commands.Start != "" {
			start := commands.Start
			out.Commands = &contract.ProjectCommands{Start: &start}
		}
	}
	if row.Sandboxes != "" {
		var sandboxes []string
		if json.Unmarshal([]byte(row.Sandboxes), &sandboxes) == nil {
			out.Sandboxes = sandboxes
		}
	}
	if row.TimeArchived != 0 {
		archived := row.TimeArchived
		out.Time.Archived = &archived
	}

	return out
}

// sessionDTO mirrors a stored session row onto the contract's Session.Info.
func sessionDTO(row model.SessionModel) contract.SessionInfo {
	out := contract.SessionInfo{
		ID:        contract.SessionID(row.ID),
		ProjectID: contract.ProjectID(row.ProjectID),
		Cost:      contract.MoneyUSD(row.Cost),
		Location:  contract.LocationPublicRef{Directory: contract.AbsolutePath(row.Directory)},
		Time: contract.SessionInfoTime{
			Created: float64(row.TimeCreated),
			Updated: float64(row.TimeUpdated),
		},
		Tokens: contract.TokenUsageInfo{
			Input:     float64(row.TokensInput),
			Output:    float64(row.TokensOutput),
			Reasoning: float64(row.TokensReason),
			Cache: contract.TokenUsageInfoCache{
				Read:  float64(row.TokensCacheR),
				Write: float64(row.TokensCacheW),
			},
		},
	}

	if row.Title != "" {
		title := row.Title
		out.Title = &title
	}
	if row.ParentID != "" {
		parent := contract.SessionID(row.ParentID)
		out.ParentID = &parent
	}
	if row.Subpath != "" {
		subpath := contract.RelativePath(row.Subpath)
		out.Subpath = &subpath
	}
	if row.AgentID != "" {
		agent := contract.AgentID(row.AgentID)
		out.Agent = &agent
	}
	if row.TimeBusy != 0 {
		value := float64(row.TimeBusy)
		out.Time.Busy = &value
	}
	if row.TimeIdle != 0 {
		value := float64(row.TimeIdle)
		out.Time.Idle = &value
	}
	if row.TimeViewed != 0 {
		value := float64(row.TimeViewed)
		out.Time.Viewed = &value
	}
	if row.TimeArchived != 0 {
		value := float64(row.TimeArchived)
		out.Time.Archived = &value
	}

	return out
}
