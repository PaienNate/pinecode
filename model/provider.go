package model

// ProviderModel is one configured model provider.
//
// The row mirrors coddy's providers[] entry: a name, a type that selects the
// adapter, and the credentials that adapter needs. Models are cached on the row
// so the UI can list them without asking the provider on every page load.
type ProviderModel struct {
	ID string `gorm:"column:id;type:text;primaryKey"`

	// Name is the stable identifier used by the adapter (openai, deepseek, ...).
	Name string `gorm:"column:name;type:text;not null;index"`
	// DisplayName is the label shown in the UI.
	DisplayName string `gorm:"column:display_name;type:text"`
	// Type selects the adapter: openai, anthropic, deepseek, kimi, codex, devin, acp.
	Type string `gorm:"column:type;type:text;not null"`

	APIKey       string `gorm:"column:api_key;type:text"`
	BaseURL      string `gorm:"column:base_url;type:text"`
	DefaultModel string `gorm:"column:default_model;type:text"`
	// Models is the cached model listing as JSON: [{"id":..,"name":..}].
	Models string `gorm:"column:models;type:text"`
	// SelectedModels is the models the user picked to keep, as JSON. Empty means
	// the user never picked and the cached listing stands in for it, which is
	// how rows made before the picker existed keep working.
	SelectedModels string `gorm:"column:selected_models;type:text"`

	Enabled bool `gorm:"column:enabled;not null;default:true"`

	TimeCreated int64 `gorm:"column:time_created"`
	TimeUpdated int64 `gorm:"column:time_updated"`
}

// TableName keeps the table name the provider service uses.
func (ProviderModel) TableName() string { return "provider" }
