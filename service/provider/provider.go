// Package provider stores the model providers the user configures and asks them
// which models they serve.
//
// The adapter work is coddy's, ported as-is: nine source types, each with its own
// authentication and model listing. This package owns the rows and calls into
// that code, so adding a provider in the UI never needs a code change.
package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"gorm.io/gorm"

	"auth/internal/host/agentconfig"
	"auth/internal/host/config"
	"auth/internal/host/idgen"
	"auth/internal/llm"
	"auth/internal/llm/clientpreset"
	"auth/internal/llm/models"
	"auth/model"
)

// ErrNotFound is returned when a provider id does not exist.
var ErrNotFound = errors.New("provider not found")

// Model is one model a provider serves.
type Model struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
	// ContextWindow is the context window in tokens. The provider's listing wins;
	// a listing that reports none (an OpenAI-compatible endpoint replying with
	// nothing but ids) falls back to the catalog compiled into the binary, so a
	// known model keeps its window instead of reading as zero. A model neither
	// source knows stays 0, which callers treat as "unknown", never as "tiny".
	ContextWindow int `json:"context_window,omitempty"`
	// ReasoningLevels and DefaultReasoning carry provider-advertised thinking /
	// reasoning effort levels (such as ACP thought_level options or Kimi model
	// catalog levels) so the composer can offer exact model-supported variants.
	ReasoningLevels    []string `json:"reasoning_levels,omitempty"`
	DefaultReasoning   string   `json:"default_reasoning,omitempty"`
	SupportedEndpoints []string `json:"supported_endpoints,omitempty"`
}

// Input is one provider row to create or update.
type Input struct {
	Balance          *BalanceConfig
	BalanceToken     *string
	Name             string
	DisplayName      string
	DisplayNamePtr   *string
	Type             string
	Mode             string
	ModePtr          *string
	Region           string
	RegionPtr        *string
	KimiIdentity     string
	KimiIdentityPtr  *string
	APIKey           string
	APIKeyCommand    string
	APIKeyCommandPtr *string
	BaseURL          string
	BaseURLPtr       *string
	UserAgent        string
	UserAgentPtr     *string
	// ClientPreset names a client fingerprint (internal/clientpreset) whose
	// request headers are simulated on every request of the row. An empty value
	// on Update leaves the stored one alone; ClientPresetPtr clears it.
	ClientPreset    string
	ClientPresetPtr *string
	Proxy           string
	ProxyPtr        *string
	TimeoutMS       *int
	ACP             *config.ACPProviderConfig
	DefaultModel    string
	DefaultModelPtr *string
	// WireAPI selects the wire protocol of an openai row: empty or "chat" for
	// /chat/completions, "responses" for the Responses API. An empty value on
	// Update leaves the stored one alone.
	WireAPI string
	// HTTPHeaders are the extra request headers the row's endpoint needs. Empty
	// on Update leaves the stored ones alone.
	HTTPHeaders map[string]string
	// SelectedModels is the list the user picked to keep. Nil leaves the row's
	// selection alone; a pointer to an empty slice clears it.
	SelectedModels *[]Model
	Enabled        *bool
}

// Create stores a provider and asks it for its model list.
//
// A provider that cannot be reached is still stored: the user configured it, and
// the listing can be refreshed later rather than losing the credentials.
func Create(ctx context.Context, db *gorm.DB, in Input) (*model.ProviderModel, error) {
	providerType := strings.TrimSpace(in.Type)
	if providerType == "" {
		return nil, errors.New("create provider: type is required")
	}
	if _, ok := config.AllowedLLMProviderTypes[providerType]; !ok {
		return nil, fmt.Errorf("create provider: unsupported type %q", in.Type)
	}
	if err := llm.ValidateWireAPI(providerType, in.WireAPI); err != nil {
		return nil, fmt.Errorf("create provider: %w", err)
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = autoSlug(db, providerType)
	}

	id, err := newID()
	if err != nil {
		return nil, err
	}

	now := model.CurrentTimeMillis()
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	timeoutMS := 0
	if in.TimeoutMS != nil {
		timeoutMS = *in.TimeoutMS
	}

	row := model.ProviderModel{
		ID:            id,
		Name:          name,
		DisplayName:   strings.TrimSpace(in.DisplayName),
		Type:          providerType,
		Mode:          strings.TrimSpace(in.Mode),
		Region:        strings.TrimSpace(in.Region),
		KimiIdentity:  strings.TrimSpace(in.KimiIdentity),
		APIKey:        strings.TrimSpace(in.APIKey),
		APIKeyCommand: strings.TrimSpace(in.APIKeyCommand),
		BaseURL:       strings.TrimSpace(in.BaseURL),
		UserAgent:     strings.TrimSpace(in.UserAgent),
		ClientPreset:  strings.TrimSpace(in.ClientPreset),
		Proxy:         normalizeProxy(in.Proxy),
		TimeoutMS:     timeoutMS,
		ACPConfig:     encodeACP(in.ACP),
		WireAPI:       in.WireAPI,
		HTTPHeaders:   encodeHeaders(in.HTTPHeaders),
		DefaultModel:  strings.TrimSpace(in.DefaultModel),
		Enabled:       enabled,
		TimeCreated:   now,
		TimeUpdated:   now,
	}
	sanitizeRowForType(&row)
	if err := validateRow(&row); err != nil {
		return nil, fmt.Errorf("create provider: %w", err)
	}
	if in.SelectedModels != nil {
		row.SelectedModels = encodeModels(withWindows(*in.SelectedModels))
	}
	row.BalanceConfig, row.BalanceToken, err = balanceUpdate(model.ProviderModel{}, row.Type, in.Balance, in.BalanceToken)
	if err != nil {
		return nil, err
	}

	// The listing is best effort: a wrong key must not lose the row.
	if models, listErr := listModels(ctx, &row); listErr == nil {
		row.Models = encodeModels(withDefaultModel(models, row.DefaultModel))
	} else {
		// The provider could not be asked; keep the model the user typed so it is
		// still selectable.
		row.Models = encodeModels(withDefaultModel(nil, row.DefaultModel))
	}

	if err := db.Create(&row).Error; err != nil {
		return nil, fmt.Errorf("create provider %s: %w", row.ID, err)
	}
	return &row, nil
}

// List returns every configured provider.
func List(db *gorm.DB) ([]model.ProviderModel, error) {
	var rows []model.ProviderModel
	if err := db.Order("time_created ASC").Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("list providers: %w", err)
	}
	return rows, nil
}

// Get returns one provider by id.
func Get(db *gorm.DB, id string) (*model.ProviderModel, error) {
	var row model.ProviderModel
	err := db.Where("id = ?", id).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get provider %s: %w", id, err)
	}
	return &row, nil
}

// Update changes a provider's settings.
func Update(db *gorm.DB, id string, in Input) (*model.ProviderModel, error) {
	stored, err := Get(db, id)
	if err != nil {
		return nil, err
	}

	// A patch may leave the type out, so the protocol is decided against the row
	// the setting will end up on rather than against an empty string.
	effectiveType := strings.TrimSpace(stored.Type)
	if strings.TrimSpace(in.Type) != "" {
		effectiveType = strings.TrimSpace(in.Type)
		if _, ok := config.AllowedLLMProviderTypes[effectiveType]; !ok {
			return nil, fmt.Errorf("update provider %s: unsupported type %q", id, effectiveType)
		}
	}

	effectiveMode := stored.Mode
	if in.ModePtr != nil {
		effectiveMode = strings.TrimSpace(*in.ModePtr)
	} else if in.Mode != "" {
		effectiveMode = strings.TrimSpace(in.Mode)
	}

	updates := map[string]any{"time_updated": model.CurrentTimeMillis()}
	balanceConfig, balanceToken, err := balanceUpdate(*stored, effectiveType, in.Balance, in.BalanceToken)
	if err != nil {
		return nil, err
	}
	updates["balance_config"] = balanceConfig
	updates["balance_token"] = balanceToken
	if effectiveType != "openai" {
		// A protocol belongs to the type that reads it. Moving a row onto a type
		// with no such switch drops the protocol and its headers, whatever value
		// the client round-tripped from the row it just read - rejecting the save
		// instead would leave a type change impossible.
		updates["wire_api"] = ""
		updates["http_headers"] = ""
	} else {
		if err := llm.ValidateWireAPI(effectiveType, in.WireAPI); err != nil {
			return nil, fmt.Errorf("update provider %s: %w", id, err)
		}
		if in.WireAPI != "" {
			updates["wire_api"] = in.WireAPI
		}
	}
	nextBaseURL := stored.BaseURL
	baseURLChanged := false
	if in.BaseURLPtr != nil {
		nextBaseURL = strings.TrimSpace(*in.BaseURLPtr)
		baseURLChanged = strings.TrimRight(nextBaseURL, "/") != strings.TrimRight(strings.TrimSpace(stored.BaseURL), "/")
	} else if in.BaseURL != "" {
		nextBaseURL = strings.TrimSpace(in.BaseURL)
		baseURLChanged = strings.TrimRight(nextBaseURL, "/") != strings.TrimRight(strings.TrimSpace(stored.BaseURL), "/")
	}
	typeChanged := strings.TrimSpace(in.Type) != "" && effectiveType != strings.TrimSpace(stored.Type)
	takesKey := providerTakesAPIKey(effectiveType, effectiveMode)
	if (baseURLChanged || typeChanged) && takesKey && (stored.APIKey != "" || len(HTTPHeaders(*stored)) > 0) {
		if strings.TrimSpace(in.APIKey) == "" && stored.APIKey != "" {
			return nil, errors.New("changing provider baseURL or type requires re-entering apiKey")
		}
		if in.HTTPHeaders == nil && len(HTTPHeaders(*stored)) > 0 {
			updates["http_headers"] = ""
		}
	}

	if in.Name != "" {
		updates["name"] = strings.TrimSpace(in.Name)
	}
	if in.DisplayNamePtr != nil {
		updates["display_name"] = strings.TrimSpace(*in.DisplayNamePtr)
	} else if in.DisplayName != "" {
		updates["display_name"] = strings.TrimSpace(in.DisplayName)
	}
	if in.Type != "" {
		updates["type"] = effectiveType
	}
	if in.APIKey != "" {
		updates["api_key"] = strings.TrimSpace(in.APIKey)
	}
	if in.APIKeyCommandPtr != nil {
		updates["api_key_command"] = strings.TrimSpace(*in.APIKeyCommandPtr)
	} else if in.APIKeyCommand != "" {
		updates["api_key_command"] = strings.TrimSpace(in.APIKeyCommand)
	}
	if in.BaseURLPtr != nil {
		updates["base_url"] = nextBaseURL
	} else if in.BaseURL != "" {
		updates["base_url"] = nextBaseURL
	}
	if in.ModePtr != nil {
		updates["mode"] = effectiveMode
	} else if in.Mode != "" {
		updates["mode"] = effectiveMode
	}
	if in.RegionPtr != nil {
		updates["region"] = strings.TrimSpace(*in.RegionPtr)
	} else if in.Region != "" {
		updates["region"] = strings.TrimSpace(in.Region)
	}
	if in.KimiIdentityPtr != nil {
		updates["kimi_identity"] = strings.TrimSpace(*in.KimiIdentityPtr)
	} else if in.KimiIdentity != "" {
		updates["kimi_identity"] = strings.TrimSpace(in.KimiIdentity)
	}
	if in.UserAgentPtr != nil {
		updates["user_agent"] = strings.TrimSpace(*in.UserAgentPtr)
	} else if in.UserAgent != "" {
		updates["user_agent"] = strings.TrimSpace(in.UserAgent)
	}
	if in.ClientPresetPtr != nil {
		updates["client_preset"] = strings.TrimSpace(*in.ClientPresetPtr)
	} else if in.ClientPreset != "" {
		updates["client_preset"] = strings.TrimSpace(in.ClientPreset)
	}
	if in.ProxyPtr != nil {
		updates["proxy"] = normalizeProxy(*in.ProxyPtr)
	} else if in.Proxy != "" {
		updates["proxy"] = normalizeProxy(in.Proxy)
	}
	if in.TimeoutMS != nil {
		updates["timeout_ms"] = *in.TimeoutMS
	}
	if in.ACP != nil {
		updates["acp_config"] = encodeACP(in.ACP)
	}
	if in.HTTPHeaders != nil && effectiveType == "openai" {
		// nil keeps what the row has (a patch that says nothing about headers);
		// an empty object clears them, which is the only way to remove a header
		// once it is stored.
		updates["http_headers"] = encodeHeaders(in.HTTPHeaders)
	}
	if in.DefaultModelPtr != nil {
		updates["default_model"] = strings.TrimSpace(*in.DefaultModelPtr)
	} else if in.DefaultModel != "" {
		updates["default_model"] = strings.TrimSpace(in.DefaultModel)
	}
	if in.SelectedModels != nil {
		updates["selected_models"] = encodeModels(withWindows(*in.SelectedModels))
	}
	if in.Enabled != nil {
		updates["enabled"] = *in.Enabled
	}

	// Apply candidate updates onto a copy to sanitize type-specific columns and validate before writing.
	candidate := *stored
	if v, ok := updates["name"].(string); ok {
		candidate.Name = v
	}
	candidate.Type = effectiveType
	if v, ok := updates["mode"].(string); ok {
		candidate.Mode = v
	}
	if v, ok := updates["region"].(string); ok {
		candidate.Region = v
	}
	if v, ok := updates["kimi_identity"].(string); ok {
		candidate.KimiIdentity = v
	}
	if v, ok := updates["api_key"].(string); ok {
		candidate.APIKey = v
	}
	if v, ok := updates["api_key_command"].(string); ok {
		candidate.APIKeyCommand = v
	}
	if v, ok := updates["base_url"].(string); ok {
		candidate.BaseURL = v
	}
	if v, ok := updates["user_agent"].(string); ok {
		candidate.UserAgent = v
	}
	if v, ok := updates["client_preset"].(string); ok {
		candidate.ClientPreset = v
	}
	if v, ok := updates["proxy"].(string); ok {
		candidate.Proxy = v
	}
	if v, ok := updates["timeout_ms"].(int); ok {
		candidate.TimeoutMS = v
	}
	if v, ok := updates["acp_config"].(string); ok {
		candidate.ACPConfig = v
	}
	sanitizeRowForType(&candidate)
	if err := validateRow(&candidate); err != nil {
		return nil, fmt.Errorf("update provider %s: %w", id, err)
	}
	// Reflect sanitized type-scoped fields into the update map so stale values from an old type are cleared.
	updates["mode"] = candidate.Mode
	updates["region"] = candidate.Region
	updates["kimi_identity"] = candidate.KimiIdentity
	updates["api_key"] = candidate.APIKey
	updates["api_key_command"] = candidate.APIKeyCommand
	updates["base_url"] = candidate.BaseURL
	updates["user_agent"] = candidate.UserAgent
	updates["client_preset"] = candidate.ClientPreset
	updates["proxy"] = candidate.Proxy
	updates["acp_config"] = candidate.ACPConfig

	if err := db.Model(&model.ProviderModel{}).Where("id = ?", id).Updates(updates).Error; err != nil {
		return nil, fmt.Errorf("update provider %s: %w", id, err)
	}

	// A model typed by hand must become selectable without a second request. The
	// user's own list wins when this request carries one.
	if in.DefaultModel != "" && in.SelectedModels == nil {
		row, err := Get(db, id)
		if err != nil {
			return nil, err
		}
		merged := withDefaultModel(KeptModels(*row), in.DefaultModel)
		if err := db.Model(&model.ProviderModel{}).Where("id = ?", id).
			Update("selected_models", encodeModels(merged)).Error; err != nil {
			return nil, fmt.Errorf("update selected models for %s: %w", id, err)
		}
	}
	return Get(db, id)
}

// Delete removes a provider.
func Delete(db *gorm.DB, id string) error {
	result := db.Where("id = ?", id).Delete(&model.ProviderModel{})
	if result.Error != nil {
		return fmt.Errorf("delete provider %s: %w", id, result.Error)
	}
	return nil
}

// draftRow builds and validates a temporary ProviderModel from draft input merged with optional stored row.
func draftRow(in Input, stored *model.ProviderModel) (*model.ProviderModel, error) {
	timeoutMS := 0
	if in.TimeoutMS != nil {
		timeoutMS = *in.TimeoutMS
	}
	row := model.ProviderModel{
		Name:          strings.TrimSpace(in.Name),
		Type:          strings.TrimSpace(in.Type),
		Mode:          strings.TrimSpace(in.Mode),
		Region:        strings.TrimSpace(in.Region),
		KimiIdentity:  strings.TrimSpace(in.KimiIdentity),
		APIKey:        strings.TrimSpace(in.APIKey),
		APIKeyCommand: strings.TrimSpace(in.APIKeyCommand),
		BaseURL:       strings.TrimSpace(in.BaseURL),
		UserAgent:     strings.TrimSpace(in.UserAgent),
		ClientPreset:  strings.TrimSpace(in.ClientPreset),
		Proxy:         normalizeProxy(in.Proxy),
		TimeoutMS:     timeoutMS,
		ACPConfig:     encodeACP(in.ACP),
		WireAPI:       in.WireAPI,
		DefaultModel:  strings.TrimSpace(in.DefaultModel),
		HTTPHeaders:   encodeHeaders(in.HTTPHeaders),
	}
	if row.Type == "" {
		return nil, errors.New("provider type is required")
	}
	if row.Name == "" {
		if stored != nil && strings.TrimSpace(stored.Name) != "" {
			row.Name = strings.TrimSpace(stored.Name)
		} else {
			row.Name = row.Type
		}
	}
	if stored != nil && row.Type == stored.Type && row.BaseURL == strings.TrimSpace(stored.BaseURL) {
		if row.APIKey == "" {
			row.APIKey = stored.APIKey
		}
		if row.APIKeyCommand == "" && in.APIKeyCommandPtr == nil {
			row.APIKeyCommand = stored.APIKeyCommand
		}
		if row.KimiIdentity == "" && in.KimiIdentityPtr == nil {
			row.KimiIdentity = stored.KimiIdentity
		}
		if row.WireAPI == "" {
			row.WireAPI = stored.WireAPI
		}
		if row.ClientPreset == "" && in.ClientPresetPtr == nil {
			row.ClientPreset = stored.ClientPreset
		}
		if in.HTTPHeaders == nil {
			row.HTTPHeaders = stored.HTTPHeaders
		}
		if in.ACP == nil {
			row.ACPConfig = stored.ACPConfig
		}
	}
	sanitizeRowForType(&row)
	if err := llm.ValidateWireAPI(row.Type, row.WireAPI); err != nil {
		return nil, err
	}
	if err := validateRow(&row); err != nil {
		return nil, err
	}
	return &row, nil
}

// ProbeModels discovers the models for a draft without modifying a stored row.
func ProbeModels(ctx context.Context, in Input, stored *model.ProviderModel) ([]Model, error) {
	row, err := draftRow(in, stored)
	if err != nil {
		return nil, err
	}
	return listModels(ctx, row)
}

// InspectACP discovers modes, auth methods, and model metadata for an ACP draft without modifying a stored row.
func InspectACP(ctx context.Context, in Input, stored *model.ProviderModel) (*llm.ACPInspectResult, error) {
	row, err := draftRow(in, stored)
	if err != nil {
		return nil, err
	}
	if row.Type != "acp" {
		return nil, errors.New("inspect ACP requires provider type acp")
	}
	return llm.InspectACP(ctx, llm.ProviderInput{
		Name:     row.Name,
		Type:     row.Type,
		ProxyURL: row.Proxy,
		Timeout:  time.Duration(row.TimeoutMS) * time.Millisecond,
		ACP:      ACP(*row),
		Model:    row.DefaultModel,
	})
}

// RefreshModels asks the provider for its models and caches them on the row.
func RefreshModels(ctx context.Context, db *gorm.DB, id string) ([]Model, error) {
	row, err := Get(db, id)
	if err != nil {
		return nil, err
	}
	fetched, err := listModels(ctx, row)
	if err != nil {
		return nil, err
	}
	updates := map[string]any{
		"models":       encodeModels(fetched),
		"time_updated": model.CurrentTimeMillis(),
	}
	// Hydrate cached metadata (context window, reasoning levels, default reasoning)
	// onto already-selected models so refreshing an existing row upgrades its picker
	// variants without making the user re-select models.
	if selected := DecodeSelected(*row); len(selected) > 0 {
		byID := make(map[string]Model, len(fetched))
		for _, m := range fetched {
			byID[m.ID] = m
		}
		changed := false
		for i := range selected {
			fresh, ok := byID[selected[i].ID]
			if !ok {
				continue
			}
			if fresh.ContextWindow > 0 && selected[i].ContextWindow != fresh.ContextWindow {
				selected[i].ContextWindow = fresh.ContextWindow
				changed = true
			}
			if len(fresh.ReasoningLevels) > 0 || len(selected[i].ReasoningLevels) > 0 {
				selected[i].ReasoningLevels = append([]string(nil), fresh.ReasoningLevels...)
				changed = true
			}
			if selected[i].DefaultReasoning != fresh.DefaultReasoning {
				selected[i].DefaultReasoning = fresh.DefaultReasoning
				changed = true
			}
		}
		if changed {
			updates["selected_models"] = encodeModels(selected)
		}
	}
	if err := db.Model(&model.ProviderModel{}).
		Where("id = ?", id).
		Updates(updates).Error; err != nil {
		return nil, fmt.Errorf("cache models for %s: %w", id, err)
	}
	return fetched, nil
}

// ModelMetadata looks up cached metadata (context window, provider-advertised
// reasoning levels) for modelID from the row's kept models, falling back to the
// full cached model listing.
func ModelMetadata(row model.ProviderModel, modelID string) (Model, bool) {
	for _, entry := range KeptModels(row) {
		if entry.ID == modelID && (len(entry.ReasoningLevels) > 0 || entry.DefaultReasoning != "") {
			return entry, true
		}
	}
	for _, entry := range DecodeModels(row) {
		if entry.ID == modelID {
			return entry, true
		}
	}
	return Model{}, false
}

// DecodeModels reads the cached listing off a row.
func DecodeModels(row model.ProviderModel) []Model {
	return decodeModels(row.Models)
}

// DecodeSelected reads the list the user picked off a row, nil when never picked.
func DecodeSelected(row model.ProviderModel) []Model {
	return decodeModels(row.SelectedModels)
}

// KeptModels is the list the model picker offers: what the user picked, or the
// cached listing for a row that predates the picker.
func KeptModels(row model.ProviderModel) []Model {
	if strings.TrimSpace(row.SelectedModels) != "" {
		return DecodeSelected(row)
	}
	return DecodeModels(row)
}

func decodeModels(raw string) []Model {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var models []Model
	if err := json.Unmarshal([]byte(raw), &models); err != nil {
		return nil
	}
	return models
}

// listModels calls the adapter that serves this provider type.
func listModels(ctx context.Context, row *model.ProviderModel) ([]Model, error) {
	entries, err := llm.ListModels(ctx, llm.ProviderInput{
		Name:         row.Name,
		Type:         row.Type,
		Mode:         row.Mode,
		Region:       row.Region,
		KimiIdentity: row.KimiIdentity,
		APIKey:       EffectiveAPIKey(ctx, *row),
		BaseURL:      row.BaseURL,
		UserAgent:    row.UserAgent,
		ClientPreset: row.ClientPreset,
		ProxyURL:     row.Proxy,
		AuthPath:     AuthPath(*row),
		Timeout:      time.Duration(row.TimeoutMS) * time.Millisecond,
		ACP:          ACP(*row),
		Model:        row.DefaultModel,
		WireAPI:      row.WireAPI,
		HTTPHeaders:  HTTPHeaders(*row),
	})
	if err != nil {
		return nil, fmt.Errorf("list models for %s: %w", row.Name, err)
	}

	models := make([]Model, 0, len(entries))
	for _, entry := range entries {
		levels := entry.ReasoningLevels
		if len(levels) == 0 && len(entry.KimiReasoningLevels) > 0 {
			levels = entry.KimiReasoningLevels
		}
		defReasoning := strings.TrimSpace(entry.DefaultReasoning)
		if defReasoning == "" {
			defReasoning = strings.TrimSpace(entry.KimiDefaultReasoning)
		}
		models = append(models, Model{
			ID:                 entry.ID,
			Name:               entry.Name,
			ContextWindow:      windowOf(entry),
			ReasoningLevels:    append([]string(nil), levels...),
			DefaultReasoning:   defReasoning,
			SupportedEndpoints: append([]string(nil), entry.SupportedEndpoints...),
		})
	}
	return models, nil
}

// windowOf is the context window a listing row stands for: what the provider
// reported, else what the catalog knows about that model id.
func windowOf(entry llm.ModelEntry) int {
	if entry.ContextWindow > 0 {
		return entry.ContextWindow
	}
	if limits, ok := models.Lookup(entry.ID); ok {
		return limits.ContextWindow
	}

	return 0
}

// Window is the context window a cached model is measured against, for callers
// that hold a provider row rather than a listing: a row cached before windows
// were stored reads the catalog, so old rows answer correctly without a refresh.
// 0 means nothing knows this model, and the caller decides what to assume.
func Window(row model.ProviderModel, modelID string) int {
	for _, entry := range KeptModels(row) {
		if entry.ID != modelID {
			continue
		}
		if entry.ContextWindow > 0 {
			return entry.ContextWindow
		}
		break
	}
	if limits, ok := models.Lookup(modelID); ok {
		return limits.ContextWindow
	}

	return 0
}

// LearnModelContextWindow persists a runtime-observed context window (such as
// ACP's usage_update.size) onto the provider row's cached and selected model
// entries. Returns true if the stored value changed so callers can publish
// model.updated only when needed.
func LearnModelContextWindow(db *gorm.DB, providerID, modelID string, window int) bool {
	if db == nil || strings.TrimSpace(providerID) == "" || strings.TrimSpace(modelID) == "" || window <= 0 {
		return false
	}
	var row model.ProviderModel
	if err := db.Where("id = ?", providerID).First(&row).Error; err != nil {
		return false
	}

	updates := map[string]any{}
	changed := false

	if selected := DecodeSelected(row); len(selected) > 0 {
		selChanged := false
		for i := range selected {
			if selected[i].ID == modelID && selected[i].ContextWindow != window {
				selected[i].ContextWindow = window
				selChanged = true
			}
		}
		if selChanged {
			updates["selected_models"] = encodeModels(selected)
			changed = true
		}
	}

	if cached := DecodeModels(row); len(cached) > 0 {
		cachedChanged := false
		for i := range cached {
			if cached[i].ID == modelID && cached[i].ContextWindow != window {
				cached[i].ContextWindow = window
				cachedChanged = true
			}
		}
		if cachedChanged {
			updates["models"] = encodeModels(cached)
			changed = true
		}
	}

	if !changed {
		return false
	}
	updates["time_updated"] = model.CurrentTimeMillis()
	if err := db.Model(&model.ProviderModel{}).Where("id = ?", providerID).Updates(updates).Error; err != nil {
		return false
	}
	return true
}

func encodeModels(models []Model) string {
	// An explicit empty list must be distinguishable from a row that was never
	// picked on, so it encodes as [] rather than null.
	if models == nil {
		models = []Model{}
	}
	encoded, err := json.Marshal(models)
	if err != nil {
		return ""
	}
	return string(encoded)
}

// withWindows fills in the context window of every model the caller reported no
// window for, from the catalog.
//
// The settings screen round-trips the picker's {id, name} pairs, and the window
// is a fact the server derives: filling it here keeps a save from erasing what
// the listing reported, and leaves the client out of it.
func withWindows(list []Model) []Model {
	out := make([]Model, len(list))
	for i, entry := range list {
		out[i] = entry
		if out[i].ContextWindow > 0 {
			continue
		}
		if limits, ok := models.Lookup(out[i].ID); ok {
			out[i].ContextWindow = limits.ContextWindow
		}
	}

	return out
}

func newID() (string, error) {
	id, err := idgen.NewPrefixedULID("prv_")
	if err != nil {
		return "", fmt.Errorf("generate provider id: %w", err)
	}
	return id, nil
}

// autoSlug picks a unique ASCII slug derived from providerType when the caller
// leaves Name empty: the first row of a type gets the type name itself (so
// conventional env vars like OPENAI_API_KEY still apply automatically), and
// additional rows get -2, -3, ... so OAuth credential files never collide.
func autoSlug(db *gorm.DB, providerType string) string {
	base := strings.ToLower(strings.TrimSpace(providerType))
	if base == "" {
		base = "provider"
	}
	if db == nil {
		return base
	}
	var existing []string
	if err := db.Model(&model.ProviderModel{}).Pluck("name", &existing).Error; err != nil {
		return base
	}
	used := make(map[string]struct{}, len(existing))
	for _, s := range existing {
		used[strings.ToLower(strings.TrimSpace(s))] = struct{}{}
	}
	if _, taken := used[base]; !taken {
		return base
	}
	for n := 2; ; n++ {
		candidate := fmt.Sprintf("%s-%d", base, n)
		if _, taken := used[candidate]; !taken {
			return candidate
		}
	}
}

// withDefaultModel makes sure a model the user typed by hand is selectable even
// when the provider does not list it: a custom deployment, a proxy, or a model
// the provider's listing endpoint omits.
func withDefaultModel(models []Model, id string) []Model {
	id = strings.TrimSpace(id)
	if id == "" {
		return models
	}
	for _, existing := range models {
		if existing.ID == id {
			return models
		}
	}
	return append(models, Model{ID: id, Name: id})
}

// encodeHeaders stores a row's extra request headers as the JSON object the
// column holds. An empty map stores nothing, so the column stays empty rather
// than holding "{}".
func encodeHeaders(headers map[string]string) string {
	if len(headers) == 0 {
		return ""
	}
	b, err := json.Marshal(headers)
	if err != nil {
		return ""
	}
	return string(b)
}

// HTTPHeaders decodes the headers stored on a row. A column that does not parse
// reads as no headers: the row was written by an older or a broken build, and a
// lost header must not cost the user their provider.
func HTTPHeaders(row model.ProviderModel) map[string]string {
	if strings.TrimSpace(row.HTTPHeaders) == "" {
		return nil
	}
	var headers map[string]string
	if json.Unmarshal([]byte(row.HTTPHeaders), &headers) != nil {
		return nil
	}
	return headers
}

// ACP decodes the ACP agent config stored on a row.
func ACP(row model.ProviderModel) *config.ACPProviderConfig {
	if strings.TrimSpace(row.ACPConfig) == "" {
		return nil
	}
	var cfg config.ACPProviderConfig
	if json.Unmarshal([]byte(row.ACPConfig), &cfg) != nil {
		return nil
	}
	return &cfg
}

func encodeACP(cfg *config.ACPProviderConfig) string {
	if cfg == nil {
		return ""
	}
	normalized := *cfg
	normalized.Command = strings.TrimSpace(normalized.Command)
	normalized.CWD = strings.TrimSpace(normalized.CWD)
	normalized.AuthMethod = strings.TrimSpace(normalized.AuthMethod)
	normalized.Permissions = strings.ToLower(strings.TrimSpace(normalized.Permissions))
	normalized.Process = strings.ToLower(strings.TrimSpace(normalized.Process))
	normalized.Modes.Agent = strings.TrimSpace(normalized.Modes.Agent)
	normalized.Modes.Plan = strings.TrimSpace(normalized.Modes.Plan)
	normalized.Modes.Ask = strings.TrimSpace(normalized.Modes.Ask)
	if len(normalized.Args) > 0 {
		args := make([]string, 0, len(normalized.Args))
		for _, a := range normalized.Args {
			if trimmed := strings.TrimSpace(a); trimmed != "" {
				args = append(args, trimmed)
			}
		}
		normalized.Args = args
	}
	if len(normalized.Env) > 0 {
		env := make(map[string]string, len(normalized.Env))
		for k, v := range normalized.Env {
			if key := strings.TrimSpace(k); key != "" {
				env[key] = v
			}
		}
		normalized.Env = env
	}
	b, err := json.Marshal(normalized)
	if err != nil {
		return ""
	}
	return string(b)
}

// ConfigFromRow projects a stored ProviderModel onto coddy's config.ProviderConfig.
func ConfigFromRow(row model.ProviderModel) config.ProviderConfig {
	return config.ProviderConfig{
		Name:          strings.TrimSpace(row.Name),
		DisplayName:   strings.TrimSpace(row.DisplayName),
		Type:          strings.TrimSpace(row.Type),
		Mode:          strings.TrimSpace(row.Mode),
		Region:        strings.TrimSpace(row.Region),
		KimiIdentity:  strings.TrimSpace(row.KimiIdentity),
		APIBase:       strings.TrimSpace(row.BaseURL),
		UserAgent:     strings.TrimSpace(row.UserAgent),
		ClientPreset:  strings.TrimSpace(row.ClientPreset),
		APIKey:        strings.TrimSpace(row.APIKey),
		APIKeyCommand: strings.TrimSpace(row.APIKeyCommand),
		Proxy:         normalizeProxy(row.Proxy),
		TimeoutMS:     row.TimeoutMS,
		ACP:           ACP(row),
	}
}

// AuthPath returns the managed OAuth credential path for a provider row.
func AuthPath(row model.ProviderModel) string {
	return config.ProviderConfigAuthPath(agentconfig.Home(), ConfigFromRow(row))
}

// EffectiveAPIKey resolves the API key for a provider row (api_key -> api_key_command -> NAME_API_KEY env).
// Keyless provider types (codex, acp, kimi subscription) always return "".
func EffectiveAPIKey(ctx context.Context, row model.ProviderModel) string {
	cfg := ConfigFromRow(row)
	return cfg.EffectiveAPIKeyContext(ctx)
}

func providerTakesAPIKey(providerType, mode string) bool {
	switch strings.TrimSpace(providerType) {
	case "codex", "acp":
		return false
	case "kimi":
		return strings.TrimSpace(mode) == "platform"
	default:
		return true
	}
}

func normalizeProxy(raw string) string {
	s := strings.TrimSpace(raw)
	switch strings.ToLower(s) {
	case config.ProxyInherit:
		return config.ProxyInherit
	case config.ProxyNone:
		return config.ProxyNone
	default:
		return s
	}
}

// sanitizeRowForType clears fields that do not belong to the row's active type.
func sanitizeRowForType(row *model.ProviderModel) {
	row.Type = strings.TrimSpace(row.Type)
	if row.Type != "openai" {
		row.WireAPI = ""
		row.HTTPHeaders = ""
	}
	if row.Type != "openai" && row.Type != "anthropic" {
		row.UserAgent = ""
	}
	if row.Type != "openai" && row.Type != "deepseek" {
		// A client fingerprint is only read on the two rows that talk to the
		// original OpenAI-shaped endpoint; another type would store it and
		// never send it.
		row.ClientPreset = ""
	}
	if row.Type != "kimi" {
		row.Mode = ""
		row.Region = ""
		row.KimiIdentity = ""
	} else {
		row.BaseURL = ""
		if row.Mode != "platform" {
			row.APIKey = ""
			row.APIKeyCommand = ""
		}
	}
	if row.Type != "acp" {
		row.ACPConfig = ""
	}
	switch row.Type {
	case "codex", "acp":
		row.BaseURL = ""
		row.APIKey = ""
		row.APIKeyCommand = ""
	case "devin":
		row.BaseURL = ""
	}
}

func validateRow(row *model.ProviderModel) error {
	if _, _, err := config.ParseProxySetting(row.Proxy); err != nil {
		return err
	}
	if row.TimeoutMS < 0 {
		return errors.New("timeout_ms must be >= 0")
	}
	if row.UserAgent != "" && row.UserAgent != "openai" && row.UserAgent != "anthropic" && row.UserAgent != "coddy" {
		return errors.New("user_agent must be openai, anthropic or coddy")
	}
	if row.ClientPreset != "" {
		if row.Type != "openai" && row.Type != "deepseek" {
			return errors.New("client_preset is only allowed for openai and deepseek")
		}
		if !clientpreset.Has(row.ClientPreset) {
			return fmt.Errorf("unknown client_preset %q", row.ClientPreset)
		}
	}
	if row.Type == "kimi" {
		switch row.Mode {
		case "", "subscription", "platform":
		default:
			return errors.New("kimi mode must be subscription or platform")
		}
		switch row.Region {
		case "", "global", "china":
		default:
			return errors.New("kimi region must be global or china")
		}
		if row.KimiIdentity != "" && !config.ValidKimiIdentity(row.KimiIdentity) {
			return errors.New("kimi_identity must be 32 or 64 lowercase hex digits")
		}
	}
	if row.Type == "acp" {
		acp := ACP(*row)
		if acp == nil || strings.TrimSpace(acp.Command) == "" {
			return errors.New("acp.command is required for an acp provider")
		}
		switch acp.Permissions {
		case "", config.ACPPermissionsAsk, config.ACPPermissionsAllow, config.ACPPermissionsDeny:
		default:
			return fmt.Errorf("acp.permissions must be ask, allow or deny, not %q", acp.Permissions)
		}
		switch acp.Process {
		case "", config.ACPProcessShared, config.ACPProcessPerSession:
		default:
			return fmt.Errorf("acp.process must be shared or per_session, not %q", acp.Process)
		}
		if acp.IdleTimeoutMS < 0 {
			return errors.New("acp.idle_timeout_ms must be >= 0")
		}
		if cwd := strings.TrimSpace(acp.CWD); cwd != "" && !filepath.IsAbs(cwd) && cwd != "~" && !strings.HasPrefix(cwd, "~/") && !strings.HasPrefix(cwd, "${CWD}") {
			return fmt.Errorf("acp.cwd must be an absolute path (or start with ~ or ${CWD}), not %q", cwd)
		}
	}
	return nil
}
