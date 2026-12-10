// Package provider stores the model providers the user configures and asks them
// which models they serve.
//
// The adapter work is coddy's, ported as-is: nine source types, each with its own
// authentication and model listing. This package owns the rows and calls into
// that code, so adding a provider in the UI never needs a code change.
package provider

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"gorm.io/gorm"

	"auth/internal/llm"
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
}

// Input is one provider row to create or update.
type Input struct {
	Balance         *BalanceConfig
	BalanceToken    *string
	Name            string
	DisplayName     string
	DisplayNamePtr  *string
	Type            string
	APIKey          string
	BaseURL         string
	BaseURLPtr      *string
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
	if strings.TrimSpace(in.Name) == "" {
		return nil, errors.New("create provider: name is required")
	}
	if strings.TrimSpace(in.Type) == "" {
		return nil, errors.New("create provider: type is required")
	}
	if err := llm.ValidateWireAPI(in.Type, in.WireAPI); err != nil {
		return nil, fmt.Errorf("create provider: %w", err)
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

	row := model.ProviderModel{
		ID:           id,
		Name:         in.Name,
		DisplayName:  in.DisplayName,
		Type:         in.Type,
		APIKey:       in.APIKey,
		BaseURL:      in.BaseURL,
		WireAPI:      in.WireAPI,
		HTTPHeaders:  encodeHeaders(in.HTTPHeaders),
		DefaultModel: in.DefaultModel,
		Enabled:      enabled,
		TimeCreated:  now,
		TimeUpdated:  now,
	}
	if in.SelectedModels != nil {
		row.SelectedModels = encodeModels(withWindows(*in.SelectedModels))
	}
	row.BalanceConfig, row.BalanceToken, err = balanceUpdate(model.ProviderModel{}, in.Type, in.Balance, in.BalanceToken)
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
	effectiveType := stored.Type
	if strings.TrimSpace(in.Type) != "" {
		effectiveType = in.Type
	}

	updates := map[string]any{"time_updated": model.CurrentTimeMillis()}
	balanceConfig, balanceToken, err := balanceUpdate(*stored, effectiveType, in.Balance, in.BalanceToken)
	if err != nil {
		return nil, err
	}
	updates["balance_config"] = balanceConfig
	updates["balance_token"] = balanceToken
	if strings.TrimSpace(effectiveType) != "openai" {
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
	typeChanged := strings.TrimSpace(in.Type) != "" && strings.TrimSpace(in.Type) != strings.TrimSpace(stored.Type)
	if (baseURLChanged || typeChanged) && (stored.APIKey != "" || len(HTTPHeaders(*stored)) > 0) {
		if strings.TrimSpace(in.APIKey) == "" && stored.APIKey != "" {
			return nil, errors.New("changing provider baseURL or type requires re-entering apiKey")
		}
		if in.HTTPHeaders == nil && len(HTTPHeaders(*stored)) > 0 {
			updates["http_headers"] = ""
		}
	}

	if in.Name != "" {
		updates["name"] = in.Name
	}
	if in.DisplayNamePtr != nil {
		updates["display_name"] = strings.TrimSpace(*in.DisplayNamePtr)
	} else if in.DisplayName != "" {
		updates["display_name"] = in.DisplayName
	}
	if in.Type != "" {
		updates["type"] = in.Type
	}
	if in.APIKey != "" {
		updates["api_key"] = in.APIKey
	}
	if in.BaseURLPtr != nil {
		updates["base_url"] = nextBaseURL
	} else if in.BaseURL != "" {
		updates["base_url"] = in.BaseURL
	}
	if in.HTTPHeaders != nil {
		// nil keeps what the row has (a patch that says nothing about headers);
		// an empty object clears them, which is the only way to remove a header
		// once it is stored.
		updates["http_headers"] = encodeHeaders(in.HTTPHeaders)
	}
	if in.DefaultModelPtr != nil {
		updates["default_model"] = strings.TrimSpace(*in.DefaultModelPtr)
	} else if in.DefaultModel != "" {
		updates["default_model"] = in.DefaultModel
	}
	if in.SelectedModels != nil {
		updates["selected_models"] = encodeModels(withWindows(*in.SelectedModels))
	}
	if in.Enabled != nil {
		updates["enabled"] = *in.Enabled
	}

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

// ProbeModels discovers the models for a draft without modifying a stored row.
func ProbeModels(ctx context.Context, in Input, stored *model.ProviderModel) ([]Model, error) {
	row := model.ProviderModel{
		Name: strings.TrimSpace(in.Name), Type: strings.TrimSpace(in.Type),
		APIKey: in.APIKey, BaseURL: strings.TrimSpace(in.BaseURL), WireAPI: in.WireAPI,
		DefaultModel: in.DefaultModel, HTTPHeaders: encodeHeaders(in.HTTPHeaders),
	}
	if row.Name == "" || row.Type == "" {
		return nil, errors.New("provider name and type are required")
	}
	if stored != nil && row.Type == stored.Type && row.BaseURL == strings.TrimSpace(stored.BaseURL) {
		if row.APIKey == "" {
			row.APIKey = stored.APIKey
		}
		if row.WireAPI == "" {
			row.WireAPI = stored.WireAPI
		}
		if in.HTTPHeaders == nil {
			row.HTTPHeaders = stored.HTTPHeaders
		}
	}
	if err := llm.ValidateWireAPI(row.Type, row.WireAPI); err != nil {
		return nil, err
	}
	return listModels(ctx, &row)
}

// RefreshModels asks the provider for its models and caches them on the row.
func RefreshModels(ctx context.Context, db *gorm.DB, id string) ([]Model, error) {
	row, err := Get(db, id)
	if err != nil {
		return nil, err
	}
	models, err := listModels(ctx, row)
	if err != nil {
		return nil, err
	}
	if err := db.Model(&model.ProviderModel{}).
		Where("id = ?", id).
		Updates(map[string]any{
			"models":       encodeModels(models),
			"time_updated": model.CurrentTimeMillis(),
		}).Error; err != nil {
		return nil, fmt.Errorf("cache models for %s: %w", id, err)
	}
	return models, nil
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
		Name:        row.Name,
		Type:        row.Type,
		APIKey:      row.APIKey,
		BaseURL:     row.BaseURL,
		Model:       row.DefaultModel,
		WireAPI:     row.WireAPI,
		HTTPHeaders: HTTPHeaders(*row),
	})
	if err != nil {
		return nil, fmt.Errorf("list models for %s: %w", row.Name, err)
	}

	models := make([]Model, 0, len(entries))
	for _, entry := range entries {
		models = append(models, Model{ID: entry.ID, Name: entry.Name, ContextWindow: windowOf(entry)})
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
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", fmt.Errorf("generate provider id: %w", err)
	}
	return "prv_" + hex.EncodeToString(buf[:]), nil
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
