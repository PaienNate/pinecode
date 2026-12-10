package contractimpl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"auth/api/contract"
	"auth/internal/agentconfig"
	"auth/internal/config"
	"auth/internal/llm"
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
		// The models the user picked to keep, not everything the provider
		// advertises: picking one is what puts it in this list.
		for _, entry := range provider.KeptModels(row) {
			settings, _ := agentConfig().ModelSettingsFor(modelReference(row, entry.ID))
			data = append(data, modelDTO(row, entry, settings))
		}
	}

	out := &contract.ModelListResponse{}
	out.Body = contract.ModelListResponseBody{
		Data:     data,
		Location: contract.LocationPublicRef{Directory: contract.AbsolutePath(dir)},
	}
	return out, nil
}

// providerModelsInput turns the contract's model list into the service's. A
// request without one leaves the row's selection alone.
func providerModelsInput(entries []contract.ProviderModel) *[]provider.Model {
	if entries == nil {
		return nil
	}
	out := make([]provider.Model, 0, len(entries))
	for _, entry := range entries {
		model := provider.Model{ID: entry.ID, Name: derefString(entry.Name)}
		if entry.ContextWindow != nil {
			model.ContextWindow = int(*entry.ContextWindow)
		}
		out = append(out, model)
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
	// The editor writes both back, so both come with the row: the protocol it
	// selected, and the headers its endpoint needs.
	wireAPI := row.WireAPI
	if wireAPI == "" {
		wireAPI = llm.WireAPIChat
	}
	info.WireAPI = &wireAPI
	info.Headers = provider.HTTPHeaders(row)

	kept := make([]contract.ProviderModel, 0, len(provider.KeptModels(row)))
	for _, entry := range provider.KeptModels(row) {
		label := entry.Name
		if label == "" {
			label = entry.ID
		}
		item := contract.ProviderModel{ID: entry.ID, Name: &label}
		// A row cached before windows were stored has none; the catalog still
		// knows the model, and this is the read every client round-trips.
		if window := provider.Window(row, entry.ID); window > 0 {
			value := int64(window)
			item.ContextWindow = &value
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
	variants := modelVariantsFor(row, entry.ID, settings)
	inputs := []string{"text"}
	limits, _ := models.Lookup(entry.ID)
	if settings.Multimodal || limits.Multimodal {
		inputs = append(inputs, "image")
	}

	cost := []contract.ModelCost{}
	if price, ok := models.LookupPrice(entry.ID); ok && (price.Input > 0 || price.Output > 0) {
		cached := price.Input
		if price.Cached != nil {
			cached = *price.Cached
		}
		cost = append(cost, contract.ModelCost{
			Input:  contract.MoneyUSDPerMillionTokens(price.Input),
			Output: contract.MoneyUSDPerMillionTokens(price.Output),
			Cache: contract.ModelCostCache{
				Read:  contract.MoneyUSDPerMillionTokens(cached),
				Write: contract.MoneyUSDPerMillionTokens(price.Input),
			},
		})
	}

	return contract.ModelInfo{
		// The id is unique across providers; modelID is the provider's own name.
		ID:         row.ID + "/" + entry.ID,
		ModelID:    entry.ID,
		Name:       name,
		ProviderID: contract.ProviderID(row.ID),
		Enabled:    true,
		Status:     "active",
		Capabilities: contract.ModelCapabilities{
			Input:  inputs,
			Output: []string{"text"},
			Tools:  true,
		},
		Limit:          contract.ModelInfoLimit{Context: int64(window), Estimated: estimated},
		Cost:           cost,
		DefaultVariant: variantPtr(settings.ReasoningDefault),
		Variants:       variants,
		Compatibility:  modelCompatibility(variants),
	}
}

// defaultReasoningLevels are what the composer offers for a model the reader
// named a reasoning default for but never listed levels for. Without them the
// selector has nothing to show even though a level was configured.
var defaultReasoningLevels = []string{"low", "medium", "high"}

// modelVariantsFor resolves the reasoning levels for a concrete provider+model:
// explicit per-model configuration wins, falling back to model-ID auto-detection
// (adjusted for Codex minimal->none and Anthropic AlwaysOn off-guard).
func modelVariantsFor(row model.ProviderModel, modelID string, settings agentconfig.ModelSettings) []contract.ModelVariant {
	effective := settings
	entryRef := modelReference(row, modelID)
	// Explicit empty slice (`reasoning_levels: []`) hides the selector rather
	// than falling back to model-ID auto-detection; nil means auto-detect.
	if effective.ReasoningLevels != nil && len(effective.ReasoningLevels) == 0 && strings.TrimSpace(effective.ReasoningDefault) == "" {
		return []contract.ModelVariant{}
	}
	if effective.ReasoningLevels == nil && strings.TrimSpace(effective.ReasoningDefault) == "" {
		effective.ReasoningLevels = config.ReasoningLevelsForProviderType(&config.ModelEntry{Model: entryRef}, row.Type)
	} else if row.Type == "codex" && len(effective.ReasoningLevels) > 0 {
		effective.ReasoningLevels = config.ReasoningLevelsForProviderType(&config.ModelEntry{
			Model:           entryRef,
			ReasoningLevels: &effective.ReasoningLevels,
		}, row.Type)
	}
	if row.Type == "anthropic" && config.ClaudeThinkingFor(modelID).AlwaysOn {
		effective.AllowReasoningOff = false
	}
	return modelVariantsFrom(effective)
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
		Balance: balanceInput(req.Body.Balance), BalanceToken: req.Body.BalanceToken,
		Name:           req.Body.Name,
		DisplayName:    derefString(req.Body.DisplayName),
		Type:           req.Body.Type,
		APIKey:         derefString(req.Body.APIKey),
		BaseURL:        derefString(req.Body.BaseURL),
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

	row, err := provider.Update(db, id, provider.Input{
		Balance: balanceInput(req.Body.Balance), BalanceToken: req.Body.BalanceToken,
		Name:            derefString(req.Body.Name),
		DisplayName:     derefString(req.Body.DisplayName),
		DisplayNamePtr:  req.Body.DisplayName,
		Type:            derefString(req.Body.Type),
		APIKey:          derefString(req.Body.APIKey),
		BaseURL:         derefString(req.Body.BaseURL),
		BaseURLPtr:      req.Body.BaseURL,
		DefaultModel:    derefString(req.Body.DefaultModel),
		DefaultModelPtr: req.Body.DefaultModel,
		SelectedModels:  providerModelsInput(req.Body.Models),
		Enabled:         req.Body.Enabled,
		WireAPI:         derefString(req.Body.WireAPI),
		HTTPHeaders:     req.Body.Headers,
	})
	if err != nil {
		if errors.Is(err, provider.ErrNotFound) {
			return nil, humaNotFound(fmt.Sprintf("provider not found: %s", id))
		}
		return nil, err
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

	if err := provider.Delete(db, id); err != nil {
		return nil, err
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
	models, err := provider.ProbeModels(ctx, provider.Input{
		Name: body.Name, Type: body.Type, BaseURL: derefString(body.BaseURL),
		APIKey: derefString(body.APIKey), DefaultModel: derefString(body.DefaultModel),
		WireAPI: derefString(body.WireAPI), HTTPHeaders: body.Headers,
	}, stored)
	if err != nil {
		// Adapter errors may contain upstream response bodies or credentials.
		return nil, humaBadRequest("could not discover models; check the provider type, address and credentials")
	}
	out := &contract.ProviderProbeResponse{Body: make([]contract.ProviderModel, 0, len(models))}
	for _, entry := range models {
		item := contract.ProviderModel{ID: entry.ID, Name: &entry.Name}
		if entry.ContextWindow > 0 {
			window := int64(entry.ContextWindow)
			item.ContextWindow = &window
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

	models, err := provider.RefreshModels(ctx, db, id)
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
	out := &contract.ProviderModelsResponse{}
	out.Body = make(contract.ProviderModelsResponseBody, 0, len(models))
	for _, model := range models {
		settings, _ := agentConfig().ModelSettingsFor(modelReference(*row, model.ID))
		out.Body = append(out.Body, modelDTO(*row, model, settings))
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
		Name:        row.Name,
		Type:        row.Type,
		Model:       modelID,
		APIKey:      row.APIKey,
		BaseURL:     row.BaseURL,
		WireAPI:     row.WireAPI,
		HTTPHeaders: provider.HTTPHeaders(row),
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
	return input
}

// modelReference is the key a model's settings are filed under: the same
// "<providerID>/<modelID>" reference the model list reports.
func modelReference(row model.ProviderModel, modelID string) string {
	return row.ID + "/" + modelID
}
