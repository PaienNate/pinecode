package contractimpl

import (
	"encoding/json"
	"strings"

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
	if row.Team != "" {
		team := row.Team
		out.Team = &team
	}
	if row.Outcome != "" {
		outcome := row.Outcome
		out.Outcome = &outcome
	}
	if ref, ok := parseSessionModel(row.Model); ok {
		out.Model = &ref
	}
	if raw := strings.TrimSpace(row.Metadata); raw != "" {
		var meta contract.SessionMetadata
		if json.Unmarshal([]byte(raw), &meta) == nil && len(meta) > 0 {
			out.Metadata = &meta
		}
	}
	if raw := strings.TrimSpace(row.Permissions); raw != "" {
		var perms contract.PermissionRuleset
		if json.Unmarshal([]byte(raw), &perms) == nil && len(perms) > 0 {
			out.Permissions = &perms
		}
	}
	if trimmed := strings.TrimSpace(row.RevertMessageID); trimmed != "" {
		revert := &contract.SessionRevert{MessageID: contract.SessionMessageID(trimmed)}
		if sid := strings.TrimSpace(row.RevertSnapshotID); sid != "" {
			snapID := contract.SnapshotID(sid)
			revert.Snapshot = &snapID
		}
		if rawFiles := strings.TrimSpace(row.RevertFiles); rawFiles != "" {
			var diffs []contract.FileDiffInfo
			if json.Unmarshal([]byte(rawFiles), &diffs) == nil && len(diffs) > 0 {
				revert.Files = diffs
			}
		}
		out.Revert = revert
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

// parseSessionModel reads the model selection a switch stored.
//
// The composer compares the selection it is about to switch to with the session's
// own and switches only when they differ. A session that reports none looks like
// it has never chosen, so every send switches again and the reader sees a
// model-switched entry that was never meant as one.
//
// The id is reported whole. The client resolves a model by looking up
// provider.models[id] in the catalog it built from model.list, and that catalog is
// keyed by the model's full "<providerID>/<modelID>" id. Reporting a bare model id
// there resolves to nothing and the composer labels the model as unavailable.
func parseSessionModel(raw string) (contract.ModelRef, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return contract.ModelRef{}, false
	}

	var stored struct {
		ID         string `json:"id"`
		ModelID    string `json:"modelID"`
		ProviderID string `json:"providerID"`
		Variant    string `json:"variant"`
	}
	if err := json.Unmarshal([]byte(trimmed), &stored); err != nil {
		return contract.ModelRef{}, false
	}

	modelID := stored.ModelID
	if modelID == "" {
		modelID = stored.ID
	}
	if modelID == "" {
		return contract.ModelRef{}, false
	}
	// A client that sends only the bare model id still gets a usable catalog key.
	if stored.ProviderID != "" && !strings.HasPrefix(modelID, stored.ProviderID+"/") {
		modelID = stored.ProviderID + "/" + modelID
	}

	ref := contract.ModelRef{ID: modelID, ProviderID: contract.ProviderID(stored.ProviderID)}
	if stored.Variant != "" {
		variant := stored.Variant
		ref.Variant = &variant
	}
	return ref, true
}
