package agentconfig

import (
	"errors"
	"fmt"
	"strings"

	"auth/internal/workspace/tooling"
)

// Team is one cadre team: a leadership group that plans and delegates, and a
// staff group that executes one task at a time and is discarded.
//
// Two seats, two scopes, no per-person permissions. A team whose lead could
// write files is not this feature with a setting changed — it is a different
// feature, which is why the tool faces live in code (agent.LeaderTools) and
// never appear in this file.
type Team struct {
	// Name is the handle a session stores and the settings page lists by.
	Name string `yaml:"name" json:"name"`

	Leadership Leadership `yaml:"leadership" json:"leadership"`
	Staff      Staff      `yaml:"staff" json:"staff"`
}

// Leadership is the planning group: one lead today, deputies later, sharing one
// clearance.
type Leadership struct {
	Lead  Member `yaml:"lead" json:"lead"`
	Scope Scope  `yaml:"scope" json:"scope"`
}

// Staff is the group of one-shot members with the clearance they all share.
type Staff struct {
	Members []Member `yaml:"members" json:"members"`
	Scope   Scope    `yaml:"scope" json:"scope"`
}

// Member is one seat: the model it runs on.
type Member struct {
	TimeoutSeconds        int    `yaml:"timeout_seconds,omitempty" mapstructure:"timeout_seconds" json:"timeout_seconds,omitempty"`
	Model                 string `yaml:"model" json:"model"`
	ContextWindowOverride int    `yaml:"context_window_override,omitempty" mapstructure:"context_window_override" json:"context_window_override,omitempty"`
}

// Scope is what a group may know about: the skills it can load and the MCP
// tools it can call.
//
// Both are clearances, so empty means none. The built-in tool face is not here
// on purpose: it is code, not configuration.
type Scope struct {
	Skills []string `yaml:"skills" json:"skills"`
	MCP    []string `yaml:"mcp" json:"mcp"`
}

// TeamCatalog is what team validation checks references against: the models the
// deployment serves, the skills a session can see, and the tools each connected
// MCP server declares.
//
// The MCP half is what is connected right now. A server that is down is not an
// error: a config must be saveable while a server restarts, so an entry naming a
// server or tool this catalog does not know becomes a warning the settings page
// shows, not a refused save.
type TeamCatalog struct {
	Models     []string
	Skills     []string
	MCPServers map[string][]string
}

// TeamWarning is one reference a team makes that the catalog cannot resolve.
type TeamWarning struct {
	Team   string
	Field  string
	Detail string
}

// Team returns the team with this name.
func (c Config) Team(name string) (Team, bool) {
	name = strings.TrimSpace(name)
	for _, team := range c.Teams {
		if team.Name == name {
			return team, true
		}
	}
	return Team{}, false
}

// ValidateTeams checks every team against the catalog.
//
// A broken reference to a model or a skill is an error: those are things the
// deployment either has or does not, and a session that started on a typo would
// fail at its first turn. An MCP entry that does not resolve is a warning,
// because MCP connections come and go.
func (c Config) ValidateTeams(cat TeamCatalog) ([]TeamWarning, error) {
	seen := make(map[string]bool, len(c.Teams))
	models := stringSet(cat.Models)
	skills := stringSet(cat.Skills)

	var warnings []TeamWarning

	// An empty MCP catalog means "no workspace was consulted", not "no server
	// exists": a team is server-scoped and a catalog is per directory, so a save
	// from the settings page has no directory to ask. Nagging about every entry in
	// that case would train the reader to ignore warnings.
	checkMCP := len(cat.MCPServers) > 0

	for _, team := range c.Teams {
		name := strings.TrimSpace(team.Name)
		if name == "" {
			return nil, errors.New("teams: a team has no name")
		}
		if seen[name] {
			return nil, fmt.Errorf("teams: %q is defined twice", name)
		}
		seen[name] = true

		lead := strings.TrimSpace(team.Leadership.Lead.Model)
		if lead == "" {
			return nil, fmt.Errorf("teams[%s]: leadership.lead.model is required", name)
		}
		if !models[lead] {
			return nil, fmt.Errorf("teams[%s]: leadership.lead.model %q is not a configured model", name, lead)
		}

		for i, member := range team.Staff.Members {
			if member.TimeoutSeconds < 0 || member.TimeoutSeconds > 86400 {
				return nil, fmt.Errorf("teams[%s]: staff.members[%d].timeout_seconds must be between 0 and 86400", name, i)
			}
			model := strings.TrimSpace(member.Model)
			if model == "" {
				return nil, fmt.Errorf("teams[%s]: staff.members[%d].model is required", name, i)
			}
			if !models[model] {
				return nil, fmt.Errorf("teams[%s]: staff.members[%d].model %q is not a configured model", name, i, model)
			}
		}

		for _, skill := range team.Leadership.Scope.Skills {
			if trimmed := strings.TrimSpace(skill); trimmed != "" && !skills[trimmed] {
				return nil, fmt.Errorf("teams[%s]: leadership.scope.skills names unknown skill %q", name, trimmed)
			}
		}
		for _, skill := range team.Staff.Scope.Skills {
			if trimmed := strings.TrimSpace(skill); trimmed != "" && !skills[trimmed] {
				return nil, fmt.Errorf("teams[%s]: staff.scope.skills names unknown skill %q", name, trimmed)
			}
		}

		for _, group := range []struct {
			field string
			scope Scope
		}{
			{"leadership.scope.mcp", team.Leadership.Scope},
			{"staff.scope.mcp", team.Staff.Scope},
		} {
			for _, entry := range group.scope.MCP {
				pick, err := tooling.ParsePick(entry)
				if err != nil {
					return nil, fmt.Errorf("teams[%s]: %s: %w", name, group.field, err)
				}
				if !checkMCP {
					continue
				}
				warnings = append(warnings, unresolvedPick(name, group.field, pick, cat.MCPServers)...)
			}
		}
	}

	return warnings, nil
}

// unresolvedPick reports the cases where an MCP entry names something that is
// not connected right now.
func unresolvedPick(team, field string, pick tooling.Pick, servers map[string][]string) []TeamWarning {
	tools, connected := servers[pick.Server]
	if !connected {
		return []TeamWarning{{
			Team:   team,
			Field:  field,
			Detail: fmt.Sprintf("mcp server %q is not connected", pick.Server),
		}}
	}
	if pick.Tool == "*" {
		return nil
	}
	for _, name := range tools {
		if name == pick.Tool {
			return nil
		}
	}
	return []TeamWarning{{
		Team:   team,
		Field:  field,
		Detail: fmt.Sprintf("mcp server %q declares no tool %q", pick.Server, pick.Tool),
	}}
}

func stringSet(values []string) map[string]bool {
	out := make(map[string]bool, len(values))
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			out[trimmed] = true
		}
	}
	return out
}
