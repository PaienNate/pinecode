package contractimpl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"auth/api/contract"
	"auth/internal/host/agentconfig"
	"auth/internal/host/config"
	"auth/internal/llm"
	"auth/internal/llm/clientpreset"
	"auth/internal/llm/models"
	"auth/model"
	"auth/service/provider"
)

// providerList answers the settings screen: the providers the user configured.
func (d Deps) providerList(in any) (any, error) {
	rdb, err := d.rdb()
	if err != nil {
		return nil, err
	}

	rows, err := provider.List(rdb)
	if err != nil {
		return nil, err
	}

	dir, err := d.resolve(requestedDirectory(in))
	if err != nil {
		return nil, err
	}

	out := &contract.ProviderListResponse{}
	out.Body = contract.ProviderListResponseBody{
		Data:     make([]contract.ProviderInfo, 0, len(rows)),
		Location: contract.LocationPublicRef{Directory: contract.AbsolutePath(dir)},
	}
	for _, row := range rows {
		out.Body.Data = append(out.Body.Data, providerDTO(row))
	}
	return out, nil
}

// providerClientPresets answers the settings screen with the client
// fingerprints an openai or deepseek row may wear.
//
// Static data from the binary, not a stored row: the screen only needs the ids
// and labels to offer, and the headers are shown so a user can see what the row
// will send before saving it.
func (d Deps) providerClientPresets() (any, error) {
	catalogue := clientpreset.Describe()
	out := &contract.ProviderClientPresetsResponse{}
	out.Body.Source = catalogue.Source
	out.Body.Note = catalogue.Note
	out.Body.Data = make([]contract.ProviderClientPreset, 0, len(catalogue.Clients))
	for _, client := range catalogue.Clients {
		preset := contract.ProviderClientPreset{
			ID:      client.ID,
			Label:   client.Label,
			Family:  client.Family,
			Note:    client.Note,
			Source:  client.Source,
			Headers: make([]contract.ProviderClientPresetHeader, 0, len(client.Headers)),
		}
		for _, header := range client.Headers {
			preset.Headers = append(preset.Headers, contract.ProviderClientPresetHeader{
				Name:  header.Name,
				Value: header.Value,
			})
		}
		out.Body.Data = append(out.Body.Data, preset)
	}
	return out, nil
}

// modelList answers with every model of every enabled provider.
//
// The listing is the cached one each provider returned when it was configured or
// last refreshed, so opening the model picker does not wait on the network.
func (d Deps) modelList(in any) (any, error) {
	rdb, err := d.rdb()
	if err != nil {
		return nil, err
	}

	dir, err := d.resolve(requestedDirectory(in))
	if err != nil {
		return nil, err
	}

	rows, err := provider.List(rdb)
	if err != nil {
		return nil, err
	}

	data := make([]contract.ModelInfo, 0, len(rows))
	for _, row := range rows {
		if !row.Enabled {
			continue
		}
		planBinding, hasPlan := resolveProviderPlanBinding(d, row)
		// The models the user picked to keep, not everything the provider
		// advertises: picking one is what puts it in this list.
		for _, entry := range provider.KeptModels(row) {
			settings, _ := agentConfig().ModelSettingsFor(modelReference(row, entry.ID))
			dto := modelDTO(row, entry, settings)
			dto.Plan = planDTO(planBinding, hasPlan, entry.ID, entry.Name)
			data = append(data, dto)
		}
	}

	out := &contract.ModelListResponse{}
	out.Body = contract.ModelListResponseBody{
		Data:     data,
		Location: contract.LocationPublicRef{Directory: contract.AbsolutePath(dir)},
	}
	return out, nil
}

func benchmarkDTO(modelID, name string) *contract.ModelBenchmarkInfo {
	b, ok := models.LookupBenchmark(modelID, name)
	if !ok {
		return nil
	}
	bi := &contract.ModelBenchmarkInfo{}
	if b.Intelligence > 0 {
		v := b.Intelligence
		bi.Intelligence = &v
	}
	if b.Coding > 0 {
		v := b.Coding
		bi.Coding = &v
	}
	if b.Summary != "" {
		s := b.Summary
		bi.Summary = &s
	}
	if b.Source != "" {
		src := b.Source
		bi.Source = &src
	}
	if bi.Intelligence == nil && bi.Coding == nil && bi.Summary == nil {
		return nil
	}
	return bi
}

func planDTO(binding models.ProviderPlanBinding, hasPlan bool, modelID, name string) *contract.ModelPlanInfo {
	if !hasPlan {
		return nil
	}
	allowance, ok := models.LookupPlanAllowance(binding.Vendor, binding.Plan, modelID, name)
	if !ok {
		return nil
	}
	label := binding.PlanLabel
	if label == "" {
		label = strings.ToUpper(binding.Plan)
	}
	planInfo := &contract.ModelPlanInfo{
		Plan:     label,
		Eligible: allowance.Eligible,
		Free:     allowance.Free,
	}
	if allowance.MonthlyCredits != "" {
		mc := allowance.MonthlyCredits
		planInfo.MonthlyCredits = &mc
	}
	return planInfo
}

func isCommandCodeProvider(row model.ProviderModel) bool {
	if cfg, err := provider.Balance(row); err == nil && cfg.Adapter == "commandcode" {
		return true
	}
	return strings.Contains(strings.ToLower(row.BaseURL), "commandcode.ai")
}

func resolveProviderPlanBinding(d Deps, row model.ProviderModel) (models.ProviderPlanBinding, bool) {
	if binding, ok := models.ProviderPlan(row.ID); ok {
		return binding, true
	}
	if !isCommandCodeProvider(row) || d.Balances == nil {
		return models.ProviderPlanBinding{}, false
	}
	snap := d.Balances.Snapshot(row)
	if plan := strings.TrimSpace(snap.Reading.Plan); plan != "" {
		if slug := models.CommandCodePlanSlug(plan); slug != "" {
			models.SetProviderPlan(row.ID, "commandcode", slug, plan)
			return models.ProviderPlanBinding{Vendor: "commandcode", Plan: slug, PlanLabel: plan}, true
		}
	}
	return models.ProviderPlanBinding{}, false
}

// providerModelsInput turns the contract's model list into the service's. A
// request without one leaves the row's selection alone.
func providerModelsInput(entries []contract.ProviderModel) *[]provider.Model {
	if entries == nil {
		return nil
	}
	out := make([]provider.Model, 0, len(entries))
	for _, entry := range entries {
		m := provider.Model{
			ID:               entry.ID,
			Name:             derefString(entry.Name),
			ReasoningLevels:  append([]string(nil), entry.ReasoningLevels...),
			DefaultReasoning: derefString(entry.DefaultReasoning),
		}
		if entry.ContextWindow != nil {
			m.ContextWindow = int(*entry.ContextWindow)
		}
		out = append(out, m)
	}
	return &out
}

// providerDTO mirrors a stored provider row onto the contract's Provider.Info.
func providerDTO(row model.ProviderModel) contract.ProviderInfo {
	name := row.DisplayName
	if name == "" {
		name = row.Name
	}

	info := contract.ProviderInfo{
		ID:   contract.ProviderID(row.ID),
		Name: name,
		// Package names the adapter that serves this row, which is what the
		// contract calls the provider's package.
		Package:    row.Type,
		Activation: "manual",
	}
	canonical := contract.ProviderID(row.Type)
	info.Canonical = &canonical
	if cfg, err := provider.Balance(row); err == nil {
		info.Balance = &contract.ProviderBalanceConfig{Adapter: cfg.Adapter, Endpoint: cfg.Endpoint, UserID: cfg.UserID, Unit: cfg.Unit, QuotaPerUnit: cfg.QuotaPerUnit}
	}
	if row.BalanceToken != "" {
		hasToken := true
		info.HasBalanceToken = &hasToken
	}

	// The editor reads the row back from this list, so everything it has to show
	// comes with it: the stable identifier, the settings, and the models the
	// user picked to keep.
	slug := row.Name
	providerType := row.Type
	baseURL := row.BaseURL
	defaultModel := row.DefaultModel
	if row.APIKey != "" {
		hasKey := true
		info.HasAPIKey = &hasKey
	}
	info.Slug = &slug
	info.Type = &providerType
	info.BaseURL = &baseURL
	info.DefaultModel = &defaultModel
	if row.Mode != "" {
		mode := row.Mode
		info.Mode = &mode
	}
	if row.Region != "" {
		region := row.Region
		info.Region = &region
	}
	if row.KimiIdentity != "" {
		identity := row.KimiIdentity
		info.KimiIdentity = &identity
	}
	if row.APIKeyCommand != "" {
		cmd := row.APIKeyCommand
		info.APIKeyCommand = &cmd
	}
	if row.UserAgent != "" {
		ua := row.UserAgent
		info.UserAgent = &ua
	}
	if row.ClientPreset != "" {
		preset := row.ClientPreset
		info.ClientPreset = &preset
	}
	if row.Proxy != "" {
		proxy := row.Proxy
		info.Proxy = &proxy
	}
	if row.TimeoutMS > 0 {
		timeout := row.TimeoutMS
		info.TimeoutMS = &timeout
	}
	if acp := provider.ACP(row); acp != nil {
		info.ACP = acpToContract(acp)
	}
	// The editor writes both back, so both come with the row: the protocol it
	// selected, and the headers its endpoint needs.
	wireAPI := row.WireAPI
	if wireAPI == "" {
		wireAPI = llm.WireAPIChat
	}
	info.WireAPI = &wireAPI
	info.Headers = provider.HTTPHeaders(row)

	kept := make([]contract.ProviderModel, 0, len(provider.KeptModels(row)))
	planBinding, hasPlan := models.ProviderPlan(row.ID)
	for _, entry := range provider.KeptModels(row) {
		label := entry.Name
		if label == "" {
			label = entry.ID
		}
		item := contract.ProviderModel{
			ID:        entry.ID,
			Name:      &label,
			Benchmark: benchmarkDTO(entry.ID, label),
			Plan:      planDTO(planBinding, hasPlan, entry.ID, label),
		}
		// A row cached before windows were stored has none; the catalog still
		// knows the model, and this is the read every client round-trips.
		if window := provider.Window(row, entry.ID); window > 0 {
			value := int64(window)
			item.ContextWindow = &value
		}
		meta := entry
		if len(meta.ReasoningLevels) == 0 && meta.DefaultReasoning == "" {
			if cached, ok := provider.ModelMetadata(row, entry.ID); ok {
				meta = cached
			}
		}
		if len(meta.ReasoningLevels) > 0 {
			item.ReasoningLevels = append([]string(nil), meta.ReasoningLevels...)
		}
		if strings.TrimSpace(meta.DefaultReasoning) != "" {
			def := strings.TrimSpace(meta.DefaultReasoning)
			item.DefaultReasoning = &def
		}
		kept = append(kept, item)
	}
	info.Models = kept
	return info
}

// modelDTO mirrors one cached model onto the contract's Model.Info.
func modelDTO(row model.ProviderModel, entry provider.Model, settings agentconfig.ModelSettings) contract.ModelInfo {
	name := entry.Name
	if name == "" {
		name = entry.ID
	}

	// The window the composer measures against and compaction will judge by: the
	// reader's own value first, then the provider's, then the catalog's, so a
	// model that never reported one is not read as zero.
	window, estimated := modelWindow(row, entry.ID)
	meta := entry
	if len(meta.ReasoningLevels) == 0 && meta.DefaultReasoning == "" {
		if cached, ok := provider.ModelMetadata(row, entry.ID); ok {
			meta = cached
		}
	}
	variants, defaultVariant := modelVariantsAndDefault(row, meta, settings)
	spec, specFound := models.LookupSpec(entry.ID)
	limits := spec.Limits()
	if !specFound {
		limits, _ = models.Estimate(entry.ID)
	}

	inputs := make([]string, 0, max(len(spec.InputModalities), 2))
	for _, mod := range spec.InputModalities {
		if !slices.Contains(inputs, mod) {
			inputs = append(inputs, mod)
		}
	}
	if !slices.Contains(inputs, "text") {
		inputs = append([]string{"text"}, inputs...)
	}
	if (settings.Multimodal || limits.Multimodal) && !slices.Contains(inputs, "image") {
		inputs = append(inputs, "image")
	}

	outputs := make([]string, 0, max(len(spec.OutputModalities), 1))
	for _, mod := range spec.OutputModalities {
		if !slices.Contains(outputs, mod) {
			outputs = append(outputs, mod)
		}
	}
	if len(outputs) == 0 {
		outputs = []string{"text"}
	}

	toolsSupported := true
	if spec.ToolCall != nil {
		toolsSupported = *spec.ToolCall
	}

	outputLimit := settings.MaxTokens
	if outputLimit <= 0 {
		outputLimit = spec.MaxTokens
	}
	if outputLimit <= 0 {
		outputLimit = limits.MaxTokens
	}
	limitInfo := contract.ModelInfoLimit{
		Context:   int64(window),
		Output:    int64(outputLimit),
		Estimated: estimated,
	}
	if spec.InputLimit > 0 {
		inLimit := int64(spec.InputLimit)
		limitInfo.Input = &inLimit
	}

	cost := []contract.ModelCost{}
	if price, ok := models.LookupPrice(entry.ID); ok && (price.Input > 0 || price.Output > 0) {
		cachedRead := price.Input
		if price.Cached != nil {
			cachedRead = *price.Cached
		}
		cachedWrite := price.Input
		if price.CacheWrite != nil {
			cachedWrite = *price.CacheWrite
		}
		cost = append(cost, contract.ModelCost{
			Input:  contract.MoneyUSDPerMillionTokens(price.Input),
			Output: contract.MoneyUSDPerMillionTokens(price.Output),
			Cache: contract.ModelCostCache{
				Read:  contract.MoneyUSDPerMillionTokens(cachedRead),
				Write: contract.MoneyUSDPerMillionTokens(cachedWrite),
			},
		})
	}

	var family *string
	if spec.Family != "" {
		f := spec.Family
		family = &f
	}
	var knowledge *string
	if spec.Knowledge != "" {
		k := spec.Knowledge
		knowledge = &k
	}
	var released float64
	if spec.ReleaseDate != "" {
		if parsed, err := time.Parse("2006-01-02", spec.ReleaseDate); err == nil {
			released = float64(parsed.UTC().UnixMilli())
		}
	}
	reasoningExplicitlyOff := settings.ReasoningLevels != nil && len(settings.ReasoningLevels) == 0 && strings.TrimSpace(settings.ReasoningDefault) == ""
	var compat *contract.ModelCompatibility
	if !reasoningExplicitlyOff {
		compat = modelCompatibilityFor(variants, spec)
	}

	return contract.ModelInfo{
		// The id is unique across providers; modelID is the provider's own name.
		Benchmark:  benchmarkDTO(entry.ID, name),
		ID:         row.ID + "/" + entry.ID,
		ModelID:    entry.ID,
		Name:       name,
		Family:     family,
		Knowledge:  knowledge,
		ProviderID: contract.ProviderID(row.ID),
		Enabled:    true,
		Status:     "active",
		Capabilities: contract.ModelCapabilities{
			Input:       inputs,
			Output:      outputs,
			Temperature: spec.Temperature,
			Tools:       toolsSupported,
		},
		Limit:          limitInfo,
		Time:           contract.ModelInfoTime{Released: released},
		Cost:           cost,
		DefaultVariant: variantPtr(defaultVariant),
		Variants:       variants,
		Compatibility:  compat,
	}
}

// defaultReasoningLevels are what the composer offers for a model the reader
// named a reasoning default for but never listed levels for. Without them the
// selector has nothing to show even though a level was configured.
var defaultReasoningLevels = []string{"low", "medium", "high"}

// modelVariantsFor resolves the reasoning levels for a concrete provider+model:
// explicit per-model configuration wins, then provider-reported levels (ACP
// thought_level / Kimi catalog), falling back to model-ID auto-detection for
// non-ACP providers.
func modelVariantsFor(row model.ProviderModel, modelID string, settings agentconfig.ModelSettings) []contract.ModelVariant {
	meta := provider.Model{ID: modelID}
	if cached, ok := provider.ModelMetadata(row, modelID); ok {
		meta = cached
	}
	variants, _ := modelVariantsAndDefault(row, meta, settings)
	return variants
}

func modelVariantsAndDefault(row model.ProviderModel, entry provider.Model, settings agentconfig.ModelSettings) ([]contract.ModelVariant, string) {
	effective := settings
	entryRef := modelReference(row, entry.ID)
	// Explicit empty slice (`reasoning_levels: []`) hides the selector rather
	// than falling back to provider metadata or model-ID auto-detection; nil
	// means inherit provider metadata / auto-detect.
	if effective.ReasoningLevels != nil && len(effective.ReasoningLevels) == 0 && strings.TrimSpace(effective.ReasoningDefault) == "" {
		return []contract.ModelVariant{}, ""
	}
	if effective.ReasoningLevels == nil && strings.TrimSpace(effective.ReasoningDefault) == "" {
		if len(entry.ReasoningLevels) > 0 {
			effective.ReasoningLevels = append([]string(nil), entry.ReasoningLevels...)
			if strings.TrimSpace(entry.DefaultReasoning) != "" {
				effective.ReasoningDefault = strings.TrimSpace(entry.DefaultReasoning)
			}
		} else if row.Type != "acp" {
			if spec, ok := models.LookupSpec(entry.ID); ok && len(spec.ReasoningEfforts) > 0 {
				efforts := append([]string(nil), spec.ReasoningEfforts...)
				effective.ReasoningLevels = config.ReasoningLevelsForProviderType(&config.ModelEntry{
					Model:           entryRef,
					ReasoningLevels: &efforts,
				}, row.Type)
				if spec.ReasoningToggle {
					effective.AllowReasoningOff = true
				}
			} else {
				effective.ReasoningLevels = config.ReasoningLevelsForProviderType(&config.ModelEntry{Model: entryRef}, row.Type)
			}
		}
	} else {
		if effective.ReasoningLevels == nil && len(entry.ReasoningLevels) > 0 {
			effective.ReasoningLevels = append([]string(nil), entry.ReasoningLevels...)
		}
		if row.Type == "codex" && len(effective.ReasoningLevels) > 0 {
			effective.ReasoningLevels = config.ReasoningLevelsForProviderType(&config.ModelEntry{
				Model:           entryRef,
				ReasoningLevels: &effective.ReasoningLevels,
			}, row.Type)
		}
	}
	if row.Type == "anthropic" && config.ClaudeThinkingFor(entry.ID).AlwaysOn {
		effective.AllowReasoningOff = false
	}
	return modelVariantsFrom(effective), strings.TrimSpace(effective.ReasoningDefault)
}

// modelVariantsFrom lists the reasoning levels the composer offers for a model.
//
// The levels come from the model's settings, so a model the reader configured
// shows exactly what they configured. A model with none stays without variants:
// inventing levels for every model would send a reasoning effort to providers
// that reject it.
func modelVariantsFrom(settings agentconfig.ModelSettings) []contract.ModelVariant {
	levels := settings.ReasoningLevels
	if len(levels) == 0 && settings.ReasoningDefault != "" {
		levels = defaultReasoningLevels
	}

	seen := make(map[string]struct{}, len(levels)+2)
	out := make([]contract.ModelVariant, 0, len(levels)+2)
	add := func(level string) {
		level = strings.TrimSpace(level)
		if level == "" {
			return
		}
		if _, ok := seen[level]; ok {
			return
		}
		seen[level] = struct{}{}
		out = append(out, contract.ModelVariant{ID: level})
	}

	for _, level := range levels {
		add(level)
	}
	// The configured default is selectable even when it is not in the list, or
	// the picker would open on a level it cannot show.
	if settings.ReasoningDefault != "off" {
		add(settings.ReasoningDefault)
	}
	if settings.AllowReasoningOff {
		add("off")
	}

	return out
}

// modelCompatibility reports the reasoning field a model that offers variants
// carries its reasoning in.
//
// The composer decides whether a model reasons at all from this or from its
// variants; without either, a model that streams reasoning is drawn as one that
// cannot.
func modelCompatibility(variants []contract.ModelVariant) *contract.ModelCompatibility {
	if len(variants) == 0 {
		return nil
	}

	field := contract.ModelReasoningField("reasoning")
	return &contract.ModelCompatibility{ReasoningField: &field}
}

func modelCompatibilityFor(variants []contract.ModelVariant, spec models.ModelSpec) *contract.ModelCompatibility {
	if len(variants) == 0 && !spec.Reasoning {
		return nil
	}
	name := "reasoning"
	if spec.InterleavedField != "" {
		name = spec.InterleavedField
	}
	field := contract.ModelReasoningField(name)
	return &contract.ModelCompatibility{ReasoningField: &field}
}

// sessionModelVariant reads the reasoning level the composer picked for a
// session. The session stores the model exactly as the composer sent it, so the
// level travels with it and nothing has to be told apart on the way in.
func sessionModelVariant(sessionModel string) string {
	if strings.TrimSpace(sessionModel) == "" {
		return ""
	}

	var selected struct {
		Variant string `json:"variant"`
	}
	if err := json.Unmarshal([]byte(sessionModel), &selected); err != nil {
		return ""
	}

	return strings.TrimSpace(selected.Variant)
}

// applySessionVariant lets the level the composer picked for this session win
// over the model's configured default.
//
// Preserves `"off"` verbatim so providers that default to thinking ON (DeepSeek,
// Anthropic OnByDefault, Qwen3, Codex, Kimi, Devin) receive an explicit disable
// rather than an empty string that falls back to backend defaults.
func applySessionVariant(settings agentconfig.ModelSettings, sessionModel string) agentconfig.ModelSettings {
	variant := sessionModelVariant(sessionModel)
	if variant == "" || variant == "inherit" {
		return settings
	}

	settings.ReasoningDefault = variant
	return settings
}

// providerCreate adds a provider and asks it which models it serves.
//
// A provider that cannot be reached is still stored: the credentials the user
// typed are kept, and the listing can be refreshed once the settings are fixed.
func (d Deps) providerCreate(ctx context.Context, in any) (any, error) {
	db, err := d.db()
	if err != nil {
		return nil, err
	}

	req, ok := in.(*contract.ProviderCreateRequest)
	if !ok {
		return nil, humaBadRequest("invalid provider request")
	}

	row, err := provider.Create(ctx, db, provider.Input{
		Balance:        balanceInput(req.Body.Balance),
		BalanceToken:   req.Body.BalanceToken,
		Name:           req.Body.Name,
		DisplayName:    derefString(req.Body.DisplayName),
		Type:           req.Body.Type,
		Mode:           derefString(req.Body.Mode),
		Region:         derefString(req.Body.Region),
		KimiIdentity:   derefString(req.Body.KimiIdentity),
		APIKey:         derefString(req.Body.APIKey),
		APIKeyCommand:  derefString(req.Body.APIKeyCommand),
		BaseURL:        derefString(req.Body.BaseURL),
		UserAgent:      derefString(req.Body.UserAgent),
		ClientPreset:   derefString(req.Body.ClientPreset),
		Proxy:          derefString(req.Body.Proxy),
		TimeoutMS:      req.Body.TimeoutMS,
		ACP:            acpFromContract(req.Body.ACP),
		DefaultModel:   derefString(req.Body.DefaultModel),
		SelectedModels: providerModelsInput(req.Body.Models),
		Enabled:        req.Body.Enabled,
		WireAPI:        derefString(req.Body.WireAPI),
		HTTPHeaders:    req.Body.Headers,
	})
	if err != nil {
		return nil, humaBadRequest(err.Error())
	}

	announceProviderChange()
	out := &contract.ProviderCreateResponse{}
	out.Body = contract.ProviderCreateResponseBody{Data: providerDTO(*row)}
	return out, nil
}

// providerUpdate changes a provider's settings.
func (d Deps) providerUpdate(ctx context.Context, in any) (any, error) {
	db, err := d.db()
	if err != nil {
		return nil, err
	}

	req, ok := in.(*contract.ProviderUpdateRequest)
	if !ok {
		return nil, humaBadRequest("invalid provider request")
	}
	id := string(req.ProviderID)
	prev, _ := provider.Get(db, id)

	row, err := provider.Update(db, id, provider.Input{
		Balance:          balanceInput(req.Body.Balance),
		BalanceToken:     req.Body.BalanceToken,
		Name:             derefString(req.Body.Name),
		DisplayName:      derefString(req.Body.DisplayName),
		DisplayNamePtr:   req.Body.DisplayName,
		Type:             derefString(req.Body.Type),
		Mode:             derefString(req.Body.Mode),
		ModePtr:          req.Body.Mode,
		Region:           derefString(req.Body.Region),
		RegionPtr:        req.Body.Region,
		KimiIdentity:     derefString(req.Body.KimiIdentity),
		KimiIdentityPtr:  req.Body.KimiIdentity,
		APIKey:           derefString(req.Body.APIKey),
		APIKeyCommand:    derefString(req.Body.APIKeyCommand),
		APIKeyCommandPtr: req.Body.APIKeyCommand,
		BaseURL:          derefString(req.Body.BaseURL),
		BaseURLPtr:       req.Body.BaseURL,
		UserAgent:        derefString(req.Body.UserAgent),
		UserAgentPtr:     req.Body.UserAgent,
		ClientPreset:     derefString(req.Body.ClientPreset),
		ClientPresetPtr:  req.Body.ClientPreset,
		Proxy:            derefString(req.Body.Proxy),
		ProxyPtr:         req.Body.Proxy,
		TimeoutMS:        req.Body.TimeoutMS,
		ACP:              acpFromContract(req.Body.ACP),
		DefaultModel:     derefString(req.Body.DefaultModel),
		DefaultModelPtr:  req.Body.DefaultModel,
		SelectedModels:   providerModelsInput(req.Body.Models),
		Enabled:          req.Body.Enabled,
		WireAPI:          derefString(req.Body.WireAPI),
		HTTPHeaders:      req.Body.Headers,
	})
	if err != nil {
		if errors.Is(err, provider.ErrNotFound) {
			return nil, humaNotFound(fmt.Sprintf("provider not found: %s", id))
		}
		return nil, humaBadRequest(err.Error())
	}

	if prev != nil && prev.Type == "acp" {
		llm.StopACPProvider(prev.Name)
	}
	if row.Type == "acp" && (prev == nil || prev.Name != row.Name) {
		llm.StopACPProvider(row.Name)
	}
	out := &contract.ProviderUpdateResponse{}
	d.Balances.Invalidate(id)
	announceProviderChange()
	out.Body = contract.ProviderUpdateResponseBody{Data: providerDTO(*row)}
	return out, nil
}

// providerRemove deletes a provider.
func (d Deps) providerRemove(in any) (any, error) {
	db, err := d.db()
	if err != nil {
		return nil, err
	}

	req, ok := in.(*contract.ProviderRemoveRequest)
	if !ok {
		return nil, humaBadRequest("invalid provider request")
	}
	id := string(req.ProviderID)
	prev, _ := provider.Get(db, id)

	if err := provider.Delete(db, id); err != nil {
		return nil, err
	}
	if prev != nil && prev.Type == "acp" {
		llm.StopACPProvider(prev.Name)
	}
	d.Balances.Invalidate(id)
	announceProviderChange()
	return &contract.ProviderRemoveResponse{}, nil
}

func (d Deps) providerProbe(ctx context.Context, in any) (any, error) {
	req, ok := in.(*contract.ProviderProbeRequest)
	if !ok {
		return nil, humaBadRequest("invalid provider request")
	}
	body := req.Body
	var stored *model.ProviderModel
	if body.ProviderID != nil {
		db, err := d.rdb()
		if err != nil {
			return nil, err
		}
		stored, err = provider.Get(db, string(*body.ProviderID))
		if errors.Is(err, provider.ErrNotFound) {
			return nil, humaNotFound("provider not found")
		}
		if err != nil {
			return nil, err
		}
	}
	probed, err := provider.ProbeModels(ctx, provider.Input{
		Name:             body.Name,
		Type:             body.Type,
		Mode:             derefString(body.Mode),
		ModePtr:          body.Mode,
		Region:           derefString(body.Region),
		RegionPtr:        body.Region,
		KimiIdentity:     derefString(body.KimiIdentity),
		KimiIdentityPtr:  body.KimiIdentity,
		BaseURL:          derefString(body.BaseURL),
		APIKey:           derefString(body.APIKey),
		APIKeyCommand:    derefString(body.APIKeyCommand),
		APIKeyCommandPtr: body.APIKeyCommand,
		UserAgent:        derefString(body.UserAgent),
		ClientPreset:     derefString(body.ClientPreset),
		Proxy:            derefString(body.Proxy),
		TimeoutMS:        body.TimeoutMS,
		ACP:              acpFromContract(body.ACP),
		DefaultModel:     derefString(body.DefaultModel),
		WireAPI:          derefString(body.WireAPI),
		HTTPHeaders:      body.Headers,
	}, stored)
	if err != nil {
		var acpErr *llm.ACPError
		if errors.As(err, &acpErr) {
			return nil, humaBadRequest(acpErr.Error())
		}
		// Adapter errors may contain upstream response bodies or credentials.
		return nil, humaBadRequest("could not discover models; check the provider type, address and credentials")
	}
	var (
		planBinding models.ProviderPlanBinding
		hasPlan     bool
	)
	if stored != nil {
		planBinding, hasPlan = resolveProviderPlanBinding(d, *stored)
	}
	out := &contract.ProviderProbeResponse{Body: make([]contract.ProviderModel, 0, len(probed))}
	for _, entry := range probed {
		item := contract.ProviderModel{
			ID:        entry.ID,
			Name:      &entry.Name,
			Benchmark: benchmarkDTO(entry.ID, entry.Name),
			Plan:      planDTO(planBinding, hasPlan, entry.ID, entry.Name),
		}
		if entry.ContextWindow > 0 {
			window := int64(entry.ContextWindow)
			item.ContextWindow = &window
		}
		if len(entry.ReasoningLevels) > 0 {
			item.ReasoningLevels = append([]string(nil), entry.ReasoningLevels...)
		}
		if strings.TrimSpace(entry.DefaultReasoning) != "" {
			def := strings.TrimSpace(entry.DefaultReasoning)
			item.DefaultReasoning = &def
		}
		out.Body = append(out.Body, item)
	}
	return out, nil
}

// providerModels asks a provider for its models again and returns them, which is
// what the UI uses instead of asking the user to type model names.
func (d Deps) providerModels(ctx context.Context, in any) (any, error) {
	db, err := d.db()
	if err != nil {
		return nil, err
	}

	req, ok := in.(*contract.ProviderModelsRequest)
	if !ok {
		return nil, humaBadRequest("invalid provider request")
	}
	id := string(req.ProviderID)

	refreshed, err := provider.RefreshModels(ctx, db, id)
	if err != nil {
		if errors.Is(err, provider.ErrNotFound) {
			return nil, humaNotFound(fmt.Sprintf("provider not found: %s", id))
		}
		// The provider is reachable but refused or failed; report it as a bad
		// request so the settings screen can show the reason.
		return nil, humaBadRequest(err.Error())
	}

	row, err := provider.Get(db, id)
	if err != nil {
		return nil, err
	}

	announceProviderChange()
	planBinding, hasPlan := resolveProviderPlanBinding(d, *row)
	out := &contract.ProviderModelsResponse{}
	out.Body = make(contract.ProviderModelsResponseBody, 0, len(refreshed))
	for _, item := range refreshed {
		settings, _ := agentConfig().ModelSettingsFor(modelReference(*row, item.ID))
		dto := modelDTO(*row, item, settings)
		dto.Plan = planDTO(planBinding, hasPlan, item.ID, item.Name)
		out.Body = append(out.Body, dto)
	}
	return out, nil
}

// announceProviderChange tells every open client to reread the catalogs a provider edit changes.
//
// Both, because the model list is built from the models each provider keeps: announcing only the
// provider leaves every session's model picker on the models the row had before the edit, which
// is why a page reload used to be the only way to see the new ones.
func announceProviderChange() {
	contract.PublishTypedEvent("provider.updated", map[string]any{})
	contract.PublishTypedEvent("model.updated", map[string]any{})
}

// providerInputFromRow is the one place a stored row becomes the adapter input a
// turn runs on. Every setting the adapter reads has to come through here, so the
// mapping can be checked without a live turn.
func providerInputFromRow(row model.ProviderModel, modelID string, settings agentconfig.ModelSettings) llm.ProviderInput {
	input := llm.ProviderInput{
		Name:                row.Name,
		Type:                row.Type,
		Mode:                row.Mode,
		Region:              row.Region,
		KimiIdentity:        row.KimiIdentity,
		Model:               modelID,
		APIKey:              provider.EffectiveAPIKey(context.Background(), row),
		BaseURL:             row.BaseURL,
		UserAgent:           row.UserAgent,
		ClientPreset:        row.ClientPreset,
		ProxyURL:            row.Proxy,
		AuthPath:            provider.AuthPath(row),
		Timeout:             time.Duration(row.TimeoutMS) * time.Millisecond,
		StreamIdleTimeout:   time.Duration(config.AgentDefaultLLMStreamIdleTimeoutMS) * time.Millisecond,
		ACP:                 provider.ACP(row),
		WireAPI:             row.WireAPI,
		HTTPHeaders:         provider.HTTPHeaders(row),
		SupportedParameters: reportedSupportedParameters(row, modelID),
		// The model's own settings from the settings screen. Without the
		// reasoning level a Responses turn carries no reasoning block at all, so
		// the model never streams its thinking and no encrypted content comes
		// back to replay across tool calls.
		ReasoningEffort: settings.ReasoningDefault,
		MaxTokens:       settings.MaxTokens,
		Temperature:     settings.Temperature,
		// TemperatureSet is reserved for explicit per-request overrides that
		// travel even next to reasoning; configured Temperature must be left
		// out when reasoning is active so Anthropic/OpenAI reasoning models do
		// not reject the request with HTTP 400.
		TemperatureSet: false,
	}
	if settings.Stream != nil && !*settings.Stream {
		input.DisableStream = true
	}
	profile := models.ProfileFor(modelID)
	// Never send temperature to models that models.dev explicitly marks as
	// rejecting the parameter (e.g. o-series / reasoning-only models).
	if !profile.TemperatureSupported {
		input.Temperature = 0
		input.TemperatureSet = false
	}
	// Clamp an explicit max_tokens override to the model's declared output
	// ceiling so misconfigured caps do not trigger upstream HTTP 400 errors.
	if profile.MaxOutputTokens > 0 && input.MaxTokens > profile.MaxOutputTokens {
		input.MaxTokens = profile.MaxOutputTokens
	}
	return input
}

// withSessionIdentity stamps the conversation a provider input runs for. An
// opencode row sends the session, its project and its parent on the wire: the
// gateway routes and caches a conversation on that id, so a provider built
// without one would look like a fresh conversation on every build. Every other
// provider ignores the three.
func withSessionIdentity(in llm.ProviderInput, session *model.SessionModel) llm.ProviderInput {
	if session == nil {
		return in
	}
	in.SessionID = session.ID
	in.ProjectID = session.ProjectID
	in.ParentSessionID = session.ParentID
	return in
}

// reportedSupportedParameters extracts cached supported_parameters for modelID
// from the provider's persisted model list so OpenRouter/RouterAI adapters know
// whether to send `reasoning: {effort}` instead of `reasoning_effort`.
func reportedSupportedParameters(row model.ProviderModel, modelID string) []string {
	if strings.TrimSpace(row.Models) == "" || strings.TrimSpace(modelID) == "" {
		return nil
	}
	var entries []map[string]any
	if json.Unmarshal([]byte(row.Models), &entries) != nil {
		return nil
	}
	for _, entry := range entries {
		id, _ := entry["id"].(string)
		if id != modelID {
			continue
		}
		raw, ok := entry["supported_parameters"].([]any)
		if !ok || len(raw) == 0 {
			return nil
		}
		out := make([]string, 0, len(raw))
		for _, item := range raw {
			if s, ok := item.(string); ok && s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

func acpFromContract(in *contract.ProviderACPConfig) *config.ACPProviderConfig {
	if in == nil {
		return nil
	}
	out := &config.ACPProviderConfig{
		Command:        in.Command,
		Args:           append([]string(nil), in.Args...),
		CWD:            in.CWD,
		AuthMethod:     in.AuthMethod,
		Permissions:    in.Permissions,
		IdleTimeoutMS:  in.IdleTimeoutMS,
		Process:        in.Process,
		ClientFSRead:   cloneBoolPtr(in.ClientFSRead),
		ClientFSWrite:  cloneBoolPtr(in.ClientFSWrite),
		ClientTerminal: cloneBoolPtr(in.ClientTerminal),
	}
	if len(in.Env) > 0 {
		out.Env = make(map[string]string, len(in.Env))
		for k, v := range in.Env {
			out.Env[k] = v
		}
	}
	if in.Modes != nil {
		out.Modes = config.ACPModes{
			Agent: in.Modes.Agent,
			Plan:  in.Modes.Plan,
			Ask:   in.Modes.Ask,
		}
	}
	return out
}

func acpToContract(in *config.ACPProviderConfig) *contract.ProviderACPConfig {
	if in == nil {
		return nil
	}
	out := &contract.ProviderACPConfig{
		Command:        in.Command,
		Args:           append([]string(nil), in.Args...),
		CWD:            in.CWD,
		AuthMethod:     in.AuthMethod,
		Permissions:    in.Permissions,
		IdleTimeoutMS:  in.IdleTimeoutMS,
		Process:        in.Process,
		ClientFSRead:   cloneBoolPtr(in.ClientFSRead),
		ClientFSWrite:  cloneBoolPtr(in.ClientFSWrite),
		ClientTerminal: cloneBoolPtr(in.ClientTerminal),
	}
	if len(in.Env) > 0 {
		out.Env = make(map[string]string, len(in.Env))
		for k, v := range in.Env {
			out.Env[k] = v
		}
	}
	if in.Modes.Agent != "" || in.Modes.Plan != "" || in.Modes.Ask != "" {
		out.Modes = &contract.ProviderACPModes{
			Agent: in.Modes.Agent,
			Plan:  in.Modes.Plan,
			Ask:   in.Modes.Ask,
		}
	}
	return out
}

func cloneBoolPtr(b *bool) *bool {
	if b == nil {
		return nil
	}
	v := *b
	return &v
}

// modelReference is the key a model's settings are filed under: the same
// "<providerID>/<modelID>" reference the model list reports.
func modelReference(row model.ProviderModel, modelID string) string {
	return row.ID + "/" + modelID
}
