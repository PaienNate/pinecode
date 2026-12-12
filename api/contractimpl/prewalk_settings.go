package contractimpl

import (
	"strings"

	"auth/api/contract"
	"auth/internal/core/agent"
	"auth/internal/host/agentconfig"
	"auth/service/provider"
	"auth/utils"
)

// prewalkView renders the settings page's data.
//
// The target list carries what the choice trades — the net window a model can
// hold and what it costs — because the reference implementation has neither and
// leaves the reader guessing which of their models is the cheap one.
func (d Deps) prewalkView() (*contract.PrewalkSettingsResponse, error) {
	db, err := d.db()
	if err != nil {
		return nil, err
	}
	cfg := agentConfig().Prewalk.Defaults()
	providers, err := provider.List(db)
	if err != nil {
		return nil, err
	}

	// The session's own model is the thing a target is measured against, and the
	// page has no session: the deployment's default model stands in.
	current, currentModel, _ := pickProviderModel(providers, "")

	targets := make([]contract.PrewalkTarget, 0, len(agentConfig().Models))
	seenTargets := make(map[string]bool)
	addTarget := func(ref string) {
		if ref == "" || seenTargets[ref] {
			return
		}
		row, apiModel, err := resolveTeamModel(providers, ref)
		if err != nil {
			return
		}
		seenTargets[ref] = true
		providerName := strings.TrimSpace(row.DisplayName)
		if providerName == "" {
			providerName = strings.TrimSpace(row.Name)
		}
		modelName := apiModel
		for _, kept := range provider.KeptModels(row) {
			if kept.ID == apiModel && strings.TrimSpace(kept.Name) != "" {
				modelName = strings.TrimSpace(kept.Name)
				break
			}
		}
		info := memberInfo(providers, agentconfig.Member{Model: ref}, agent.StaffTools())
		targets = append(targets, contract.PrewalkTarget{
			Model:        ref,
			ProviderName: providerName,
			ModelName:    modelName,
			NetTokens:    info.NetTokens,
			Price:        formatPrice(info.PriceInput),
			Estimated:    info.WindowEstimated,
			PriceInput:   info.PriceInput,
		})
	}
	for _, entry := range agentConfig().Models {
		addTarget(entry.Model)
	}
	for _, row := range providers {
		if !row.Enabled {
			continue
		}
		for _, kept := range provider.KeptModels(row) {
			addTarget(modelReference(row, kept.ID))
		}
	}

	out := &contract.PrewalkSettingsResponse{}
	out.Body = contract.PrewalkSettings{
		Enabled:            cfg.Enabled,
		From:               cfg.From,
		Into:               cfg.Into,
		Auto:               cfg.Auto,
		AutoTarget:         cfg.AutoTarget,
		Threshold:          cfg.Threshold,
		EscalateTimeoutMs:  cfg.EscalateTimeoutMs,
		JudgeURL:           cfg.JudgeURL,
		JudgeModel:         cfg.JudgeModel,
		JudgeKeyConfigured: strings.TrimSpace(cfg.JudgeKey) != "",
		JudgeTimeout:       cfg.JudgeTimeout,
		Targets:            targets,
	}
	if cfg.Arms() && current.ID != "" {
		out.Body.Warning = prewalkTargetWarning(current, currentModel, providers, cfg.Into)
	}
	return out, nil
}

// prewalkUpdate stages one change and writes it.
//
// Nothing here is refused for being a poor trade: a target that costs more or
// holds less is reported as a warning, because the reader may want the stronger
// model to finish and only they know that.
func (d Deps) prewalkUpdate(req *contract.PrewalkUpdateRequest) (any, error) {
	db, err := d.db()
	if err != nil {
		return nil, err
	}
	cfg := utils.Current()
	next := cfg.Agent.Prewalk
	body := req.Body

	if body.Enabled != nil {
		next.Enabled = *body.Enabled
	}
	if body.From != nil {
		next.From = strings.TrimSpace(*body.From)
	}
	if body.Into != nil {
		next.Into = strings.TrimSpace(*body.Into)
	}
	if body.Auto != nil {
		next.Auto = strings.TrimSpace(*body.Auto)
	}
	if body.AutoTarget != nil {
		next.AutoTarget = strings.TrimSpace(*body.AutoTarget)
	}
	if body.Threshold != nil {
		next.Threshold = *body.Threshold
	}
	if body.EscalateTimeoutMs != nil {
		next.EscalateTimeoutMs = *body.EscalateTimeoutMs
	}
	if body.JudgeURL != nil {
		next.JudgeURL = strings.TrimSpace(*body.JudgeURL)
	}
	if body.JudgeModel != nil {
		next.JudgeModel = strings.TrimSpace(*body.JudgeModel)
	}
	if body.JudgeKey != nil {
		next.JudgeKey = strings.TrimSpace(*body.JudgeKey)
	}
	if body.JudgeTimeout != nil {
		next.JudgeTimeout = *body.JudgeTimeout
	}
	next = next.Defaults()

	// A target that does not resolve is refused: unlike a warning, a typo here
	// would silently leave every session unarmed.
	if next.Arms() {
		providers, err := provider.List(db)
		if err != nil {
			return nil, err
		}
		if _, _, err := resolvePrewalkTarget(providers, next.Into); err != nil {
			return nil, humaBadRequest(err.Error())
		}
	}

	staged := *cfg
	staged.Agent.Prewalk = next
	if err := utils.WriteConfig(&staged); err != nil {
		return nil, err
	}
	contract.PublishTypedEvent("config.updated", map[string]any{})
	return d.prewalkView()
}
