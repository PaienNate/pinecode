package contractimpl

import (
	"encoding/json"
	"fmt"
	"strings"

	"gorm.io/gorm"

	"auth/api/contract"
	"auth/internal/core/agent"
	"auth/internal/host/agentconfig"
	"auth/internal/llm/models"
	"auth/internal/workspace/tools"
	"auth/model"
	"auth/service/provider"
	"auth/utils"
)

// Estimates behind the net-token figure a team reports.
//
// It is an estimate on purpose: the exact number depends on the tokenizer of a
// model this process may never call, and a figure that is a little pessimistic is
// the useful one — a leader that splits work slightly too small re-delegates, one
// that splits too large loses the whole run to an overflow.
const (
	// estimateBytesPerToken converts prompt and schema bytes to tokens.
	estimateBytesPerToken = 4
	// estimateSystemPromptTokens reserves room for the role prompt itself,
	// including the roster it carries.
	estimateSystemPromptTokens = 1500
	// estimateDefaultOutputTokens reserves room for the answer when the model's
	// own max_tokens is not configured.
	estimateDefaultOutputTokens = 8192
)

// teamList answers team.list.
func (d Deps) teamList(in any) (any, error) {
	if _, ok := in.(*contract.TeamListRequest); !ok {
		return nil, humaBadRequest("invalid team list request")
	}

	db, err := d.db()
	if err != nil {
		return nil, err
	}

	out := &contract.TeamListResponse{}
	out.Body.Data = make([]contract.TeamInfo, 0, 4)
	providers, err := provider.List(db)
	if err != nil {
		return nil, err
	}
	for _, team := range utils.Current().Agent.Teams {
		out.Body.Data = append(out.Body.Data, teamInfo(providers, team))
	}

	return out, nil
}

// teamSave answers team.save.
//
// A reference to a model or a skill that the deployment does not have is refused:
// a session started on that typo would fail at its first turn, long after the
// person who could fix it stopped looking. An MCP server that is merely down is a
// warning — connections come and go, and a config must stay saveable while one
// restarts.
func (d Deps) teamSave(in any) (any, error) {
	req, ok := in.(*contract.TeamSaveRequest)
	if !ok {
		return nil, humaBadRequest("invalid team save request")
	}

	db, err := d.db()
	if err != nil {
		return nil, err
	}

	team := teamFromInfo(req.Body.Team)
	if strings.TrimSpace(team.Name) == "" {
		return nil, humaBadRequest("team name is required")
	}

	cfg := utils.Current()
	next := append([]agentconfig.Team(nil), cfg.Agent.Teams...)

	replaced := false
	for i := range next {
		if next[i].Name == team.Name {
			next[i] = team
			replaced = true
			break
		}
	}
	if !replaced {
		next = append(next, team)
	}

	dir, err := d.resolve(req.LocationDirectory)
	if err != nil {
		return nil, err
	}
	catalog, err := d.teamCatalog(db, dir)
	if err != nil {
		return nil, err
	}

	probe := cfg.Agent
	// An unrelated team may refer to skills in a different workspace.
	probe.Teams = []agentconfig.Team{team}
	warnings, err := probe.ValidateTeams(catalog)
	if err != nil {
		return nil, humaBadRequest(err.Error())
	}

	staged := *cfg
	staged.Agent.Teams = next
	if err := utils.WriteConfig(&staged); err != nil {
		return nil, err
	}
	contract.PublishTypedEvent("config.updated", map[string]any{})
	// The process reads the file it just wrote, so the next turn in any session
	// sees the team without a restart — the same contract the other settings
	// handlers keep.

	out := &contract.TeamSaveResponse{}
	out.Body.Warnings = make([]contract.TeamWarningInfo, 0, len(warnings))
	for _, warning := range warnings {
		out.Body.Warnings = append(out.Body.Warnings, contract.TeamWarningInfo{
			Team:   warning.Team,
			Field:  warning.Field,
			Detail: warning.Detail,
		})
	}

	return out, nil
}

// teamDelete answers team.delete.
//
// A session still naming the team is not touched: it falls back to a single model
// at its next turn, which is what the prompt path does when a team does not
// resolve. Refusing the delete instead would leave the reader stuck with a team
// they cannot remove.
func (d Deps) teamDelete(in any) (any, error) {
	req, ok := in.(*contract.TeamDeleteRequest)
	if !ok {
		return nil, humaBadRequest("invalid team delete request")
	}

	name := strings.TrimSpace(req.Name)
	if name == "" {
		return nil, humaBadRequest("team name is required")
	}

	cfg := utils.Current()
	next := make([]agentconfig.Team, 0, len(cfg.Agent.Teams))
	found := false
	for _, team := range cfg.Agent.Teams {
		if team.Name == name {
			found = true
			continue
		}
		next = append(next, team)
	}
	if !found {
		return nil, humaNotFound(fmt.Sprintf("team not found: %s", name))
	}

	staged := *cfg
	staged.Agent.Teams = next
	if err := utils.WriteConfig(&staged); err != nil {
		return nil, err
	}
	contract.PublishTypedEvent("config.updated", map[string]any{})

	return &contract.TeamDeleteResponse{}, nil
}

// sessionTeamSet answers session.team.set: the hand-over a person does when a
// lead runs out of room or out of credit.
//
// The next turn reads these columns, so the team, the model and the agent change
// in one transaction — a half-written hand-over shows a new lead on screen and
// runs the old one, which is silent and expensive.
func (d Deps) sessionTeamSet(in any) (any, error) {
	req, ok := in.(*contract.SessionTeamSetRequest)
	if !ok {
		return nil, humaBadRequest("invalid session team request")
	}

	sessionID := string(req.SessionID)
	teamName := strings.TrimSpace(req.Body.Team)

	db, err := d.db()
	if err != nil {
		return nil, err
	}
	if err := requireSession(db, sessionID); err != nil {
		return nil, err
	}

	updates := map[string]any{"team": teamName}
	var modelRef *contract.ModelRef

	if teamName != "" {
		lead, err := teamLeadModel(db, teamName)
		if err != nil {
			return nil, err
		}
		modelRef = &lead
		encoded, err := json.Marshal(lead)
		if err != nil {
			return nil, err
		}
		updates["model"] = string(encoded)
	}

	persist := func() error {
		return db.Model(&model.SessionModel{}).Where("id = ?", sessionID).Updates(updates).Error
	}
	if err := d.Runs.selectModel(sessionID, persist); err != nil {
		return nil, fmt.Errorf("store team: %w", err)
	}

	event := map[string]any{
		"sessionID": sessionID,
		"team":      teamName,
	}
	if modelRef != nil {
		event["model"] = modelRef
	}
	contract.PublishTypedEvent("session.team.changed", event)

	return &contract.SessionTeamSetResponse{}, nil
}

func teamLeadModel(db *gorm.DB, name string) (contract.ModelRef, error) {
	team, ok := agentConfig().Team(name)
	if !ok {
		return contract.ModelRef{}, humaNotFound(fmt.Sprintf("team not found: %s", name))
	}
	rows, err := provider.List(db)
	if err != nil {
		return contract.ModelRef{}, err
	}
	_, _, variant := splitModelRefWithVariant(team.Leadership.Lead.Model)
	row, id, err := resolveTeamModel(rows, team.Leadership.Lead.Model)
	if err != nil {
		return contract.ModelRef{}, humaBadRequest(err.Error())
	}
	if !row.Enabled {
		return contract.ModelRef{}, humaBadRequest("team lead provider is disabled: " + row.Name)
	}
	for _, entry := range provider.KeptModels(row) {
		if entry.ID == id {
			return contract.ModelRef{
				ID:         row.ID + "/" + id,
				ProviderID: contract.ProviderID(row.ID),
				Variant:    variantPtr(variant),
			}, nil
		}
	}
	return contract.ModelRef{}, humaBadRequest("team lead model is no longer configured: " + team.Leadership.Lead.Model)
}

// teamInfo resolves one configured team into the numbers a reader decides with.
func teamInfo(providers []model.ProviderModel, team agentconfig.Team) contract.TeamInfo {
	info := contract.TeamInfo{
		Name: team.Name,
		Leadership: contract.TeamGroupInfo{
			Members: []contract.TeamMemberInfo{memberInfo(providers, team.Leadership.Lead, agent.LeaderTools())},
			Scope: contract.TeamScopeInfo{
				Skills: nonNilStrings(team.Leadership.Scope.Skills),
				MCP:    nonNilStrings(team.Leadership.Scope.MCP),
			},
		},
		Staff: contract.TeamGroupInfo{
			Members: make([]contract.TeamMemberInfo, 0, len(team.Staff.Members)),
			Scope: contract.TeamScopeInfo{
				Skills: nonNilStrings(team.Staff.Scope.Skills),
				MCP:    nonNilStrings(team.Staff.Scope.MCP),
			},
		},
	}

	for _, member := range team.Staff.Members {
		info.Staff.Members = append(info.Staff.Members, memberInfo(providers, member, agent.StaffTools()))
	}

	return info
}

// memberInfo reports what one seat can hold and what it costs.
func memberInfo(providers []model.ProviderModel, member agentconfig.Member, face []string) contract.TeamMemberInfo {
	out := contract.TeamMemberInfo{TimeoutSeconds: member.TimeoutSeconds, Model: member.Model, ContextWindowOverride: member.ContextWindowOverride}
	row, apiModel, err := resolveTeamModel(providers, member.Model)
	_, _, variant := splitModelRefWithVariant(member.Model)
	window := member.ContextWindowOverride
	if err == nil {
		out.Model = modelReference(row, apiModel)
		if variant != "" {
			out.Model += "#" + variant
		}
		if window == 0 {
			window, out.WindowEstimated = modelWindow(row, apiModel)
		}
	}
	out.ContextWindow = int64(window)
	out.NetTokens = int64(netTokens(window, face))

	if price, ok := models.LookupPrice(apiModel); ok && price.Input > 0 {
		value := price.Input
		out.PriceInput = &value
	}

	return out
}

// netTokens is what a seat can hold once its own overhead is taken out.
//
// The tool schemas are measured, not guessed: the loadout the role would receive
// is built and its schemas are counted, which is the one part of the overhead
// that varies by role. MCP tools are left out — a face that names picks adds only
// what an operator chose, and a server that is down would otherwise make the
// number move.
func netTokens(window int, face []string) int {
	if window <= 0 {
		return 0
	}

	schemaBytes := 0
	for _, tool := range tools.Loadout(nil, tools.Face{Tools: face}) {
		schemaBytes += len(tool.Parameters()) + len(tool.Description())
	}

	overhead := estimateSystemPromptTokens + schemaBytes/estimateBytesPerToken + estimateDefaultOutputTokens
	if overhead >= window {
		return 0
	}
	return window - overhead
}

// splitModelRef splits "provider/model[#variant]" into provider and bare model id.
func splitModelRef(ref string) (string, string) {
	p, m, _ := splitModelRefWithVariant(ref)
	return p, m
}

// splitModelRefWithVariant splits "provider/model#variant" into provider, bare
// model id, and optional variant suffix.
func splitModelRefWithVariant(ref string) (string, string, string) {
	trimmed := strings.TrimSpace(ref)
	base, variant, _ := strings.Cut(trimmed, "#")
	base = strings.TrimSpace(base)
	variant = strings.TrimSpace(variant)
	if name, model, ok := strings.Cut(base, "/"); ok {
		return name, model, variant
	}
	return "", base, variant
}

func nonNilStrings(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}
