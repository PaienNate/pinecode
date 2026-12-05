package contractimpl

import (
	"context"
	"errors"
	"fmt"

	"auth/api/contract"
	"auth/internal/agentconfig"
	"auth/internal/llm"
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
			data = append(data, modelDTO(row, entry))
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

	// The editor reads the row back from this list, so everything it has to show
	// comes with it: the stable identifier, the settings, and the models the
	// user picked to keep.
	slug := row.Name
	providerType := row.Type
	baseURL := row.BaseURL
	apiKey := row.APIKey
	defaultModel := row.DefaultModel
	info.Slug = &slug
	info.Type = &providerType
	info.BaseURL = &baseURL
	info.APIKey = &apiKey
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
func modelDTO(row model.ProviderModel, entry provider.Model) contract.ModelInfo {
	name := entry.Name
	if name == "" {
		name = entry.ID
	}

	// The window the composer measures against and compaction will judge by: the
	// reader's own value first, then the provider's, then the catalog's, so a
	// model that never reported one is not read as zero.
	window := modelWindow(row, entry.ID)

	return contract.ModelInfo{
		// The id is unique across providers; modelID is the provider's own name.
		ID:         row.ID + "/" + entry.ID,
		ModelID:    entry.ID,
		Name:       name,
		ProviderID: contract.ProviderID(row.ID),
		Enabled:    true,
		Status:     "active",
		Capabilities: contract.ModelCapabilities{
			Input:  []string{"text"},
			Output: []string{"text"},
			Tools:  true,
		},
		Limit:    contract.ModelInfoLimit{Context: int64(window)},
		Cost:     []contract.ModelCost{},
		Variants: []contract.ModelVariant{},
	}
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
		Name:           derefString(req.Body.Name),
		DisplayName:    derefString(req.Body.DisplayName),
		Type:           derefString(req.Body.Type),
		APIKey:         derefString(req.Body.APIKey),
		BaseURL:        derefString(req.Body.BaseURL),
		DefaultModel:   derefString(req.Body.DefaultModel),
		SelectedModels: providerModelsInput(req.Body.Models),
		Enabled:        req.Body.Enabled,
		WireAPI:        derefString(req.Body.WireAPI),
		HTTPHeaders:    req.Body.Headers,
	})
	if err != nil {
		if errors.Is(err, provider.ErrNotFound) {
			return nil, humaNotFound(fmt.Sprintf("provider not found: %s", id))
		}
		return nil, err
	}

	out := &contract.ProviderUpdateResponse{}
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
	return &contract.ProviderRemoveResponse{}, nil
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

	out := &contract.ProviderModelsResponse{}
	out.Body = make(contract.ProviderModelsResponseBody, 0, len(models))
	for _, model := range models {
		out.Body = append(out.Body, modelDTO(*row, model))
	}
	return out, nil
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
		// A stored temperature of zero is indistinguishable from "not
		// configured" in the file, so only a non-zero one is sent as a choice.
		TemperatureSet: settings.Temperature != 0,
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
