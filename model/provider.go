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
	// Type selects the adapter: openai, anthropic, deepseek, neuraldeep, opencode, kimi, codex, devin, acp.
	Type string `gorm:"column:type;type:text;not null"`

	// Mode selects Kimi credential mode: "" / "subscription" or "platform".
	Mode string `gorm:"column:mode;type:text"`
	// Region selects Kimi regional deployment: "" / "global" or "china".
	Region string `gorm:"column:region;type:text"`
	// KimiIdentity is the stable random hex identity isolating managed Kimi credentials.
	KimiIdentity string `gorm:"column:kimi_identity;type:text"`

	APIKey string `gorm:"column:api_key;type:text"`
	// APIKeyCommand is an optional credential-helper shell command used when APIKey is empty.
	APIKeyCommand string `gorm:"column:api_key_command;type:text"`
	BaseURL       string `gorm:"column:base_url;type:text"`
	// UserAgent selects the client identity for openai/anthropic: "", "openai", "anthropic", or "coddy".
	UserAgent string `gorm:"column:user_agent;type:text"`
	// ClientPreset names a client fingerprint (internal/clientpreset) whose
	// request headers are simulated on every request of this row. Only rows of
	// type openai and deepseek read it; empty means no simulation.
	ClientPreset string `gorm:"column:client_preset;type:text"`
	// Proxy routes every request of this provider: "", "inherit", "none", or proxy URL.
	Proxy string `gorm:"column:proxy;type:text"`
	// TimeoutMS bounds each HTTP request in milliseconds; 0 disables client timeout.
	TimeoutMS int `gorm:"column:timeout_ms;type:integer"`
	// ACPConfig holds the JSON-encoded ACP agent settings for rows of type "acp".
	ACPConfig string `gorm:"column:acp_config;type:text"`

	BalanceConfig string `gorm:"column:balance_config;type:text"`
	BalanceToken  string `gorm:"column:balance_token;type:text" json:"-"`
	// WireAPI names the protocol an openai row speaks: empty or "chat" for
	// /chat/completions, "responses" for the Responses API. Empty on every row
	// created before the field existed, which is exactly the chat path.
	WireAPI string `gorm:"column:wire_api;type:text"`
	// HTTPHeaders are the extra request headers the row's endpoint needs, stored
	// as the JSON object {"name":"value"}. Empty means none.
	HTTPHeaders  string `gorm:"column:http_headers;type:text"`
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
