package contractimpl

import (
	"fmt"
	"strings"

	"gorm.io/gorm"

	"auth/api/contract"
	"auth/internal/host/agentconfig"
	"auth/model"
	"auth/service/provider"
)

// teamFromInfo converts the wire shape back into configuration.
//
// Only the configured halves cross over: the windows, prices and net figures are
// derived on the way out and are meaningless on the way in.
func teamFromInfo(info contract.TeamSaveTeam) agentconfig.Team {
	team := agentconfig.Team{
		Name: strings.TrimSpace(info.Name),
		Leadership: agentconfig.Leadership{
			Scope: agentconfig.Scope{
				Skills: scopeStrings(info.Leadership.Scope.Skills),
				MCP:    scopeStrings(info.Leadership.Scope.MCP),
			},
		},
		Staff: agentconfig.Staff{
			Scope: agentconfig.Scope{
				Skills: scopeStrings(info.Staff.Scope.Skills),
				MCP:    scopeStrings(info.Staff.Scope.MCP),
			},
		},
	}

	if len(info.Leadership.Members) > 0 {
		lead := info.Leadership.Members[0]
		team.Leadership.Lead = agentconfig.Member{
			Model:                 strings.TrimSpace(lead.Model),
			ContextWindowOverride: lead.ContextWindowOverride,
			TimeoutSeconds:        lead.TimeoutSeconds,
		}
	}
	for _, member := range info.Staff.Members {
		model := strings.TrimSpace(member.Model)
		if model == "" {
			continue
		}
		team.Staff.Members = append(team.Staff.Members, agentconfig.Member{Model: model, ContextWindowOverride: member.ContextWindowOverride, TimeoutSeconds: member.TimeoutSeconds})
	}

	return team
}

// teamCatalog is what team validation checks references against: the models this
// deployment serves, the skills a session can see, and the MCP tools connected now.
func (d Deps) teamCatalog(db *gorm.DB, dir string) (agentconfig.TeamCatalog, error) {
	providers, err := provider.List(db)
	if err != nil {
		return agentconfig.TeamCatalog{}, err
	}

	catalog := agentconfig.TeamCatalog{Models: make([]string, 0, len(providers)), MCPServers: map[string][]string{}}
	for _, row := range providers {
		if !row.Enabled {
			continue
		}
		for _, entry := range provider.KeptModels(row) {
			catalog.Models = append(catalog.Models, modelReference(row, entry.ID), row.Name+"/"+entry.ID)
		}
	}

	all, _ := d.skillCatalogItems(dir)
	for _, skill := range all {
		catalog.Skills = append(catalog.Skills, skill.Name)
	}

	// An MCP catalog is per workspace, and a team is server-scoped, so there is
	// no single directory to ask. The empty catalog is treated as "nothing to
	// check" by ValidateTeams rather than "nothing exists", which is what keeps a
	// workspace with servers from producing warnings on every save.
	return catalog, nil
}

// scopeStrings drops the blank entries a settings form leaves behind.
func scopeStrings(values []string) []string {
	if len(values) == 0 {
		return nil
	}
	out := make([]string, 0, len(values))
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// resolveTeamModel finds the provider row and API model a team's lead names.
func resolveTeamModel(providers []model.ProviderModel, ref string) (model.ProviderModel, string, error) {
	providerName, apiModel := splitModelRef(ref)
	if providerName == "" || apiModel == "" {
		return model.ProviderModel{}, "", fmt.Errorf("model %q: want provider/model", ref)
	}

	for _, row := range providers {
		if row.ID == providerName {
			return row, apiModel, nil
		}
	}
	for _, row := range providers {
		if row.Name == providerName {
			return row, apiModel, nil
		}
	}

	return model.ProviderModel{}, "", fmt.Errorf("model %q: provider %q is not configured", ref, providerName)
}
