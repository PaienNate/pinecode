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
	"auth/model"
)

// ErrNotFound is returned when a provider id does not exist.
var ErrNotFound = errors.New("provider not found")

// Model is one model a provider serves.
type Model struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
}

// Input is one provider row to create or update.
type Input struct {
	Name         string
	DisplayName  string
	Type         string
	APIKey       string
	BaseURL      string
	DefaultModel string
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
		return nil, fmt.Errorf("create provider: name is required")
	}
	if strings.TrimSpace(in.Type) == "" {
		return nil, fmt.Errorf("create provider: type is required")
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
		DefaultModel: in.DefaultModel,
		Enabled:      enabled,
		TimeCreated:  now,
		TimeUpdated:  now,
	}
	if in.SelectedModels != nil {
		row.SelectedModels = encodeModels(*in.SelectedModels)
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
	if _, err := Get(db, id); err != nil {
		return nil, err
	}

	updates := map[string]any{"time_updated": model.CurrentTimeMillis()}
	if in.Name != "" {
		updates["name"] = in.Name
	}
	if in.DisplayName != "" {
		updates["display_name"] = in.DisplayName
	}
	if in.Type != "" {
		updates["type"] = in.Type
	}
	if in.APIKey != "" {
		updates["api_key"] = in.APIKey
	}
	if in.BaseURL != "" {
		updates["base_url"] = in.BaseURL
	}
	if in.DefaultModel != "" {
		updates["default_model"] = in.DefaultModel
	}
	if in.SelectedModels != nil {
		updates["selected_models"] = encodeModels(*in.SelectedModels)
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
		Name:    row.Name,
		Type:    row.Type,
		APIKey:  row.APIKey,
		BaseURL: row.BaseURL,
		Model:   row.DefaultModel,
	})
	if err != nil {
		return nil, fmt.Errorf("list models for %s: %w", row.Name, err)
	}

	models := make([]Model, 0, len(entries))
	for _, entry := range entries {
		models = append(models, Model{ID: entry.ID, Name: entry.Name})
	}
	return models, nil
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
