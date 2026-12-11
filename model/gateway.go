package model

import (
	"encoding/json"
	"errors"
	"time"

	"gorm.io/gorm"

	"auth/internal/gateway"
)

// GatewayChannelModel persists one configured IM bot channel.
type GatewayChannelModel struct {
	ID               string `gorm:"column:id;type:text;primaryKey"`
	Name             string `gorm:"column:name;type:text;not null"`
	Platform         string `gorm:"column:platform;type:text;not null;index"`
	Enabled          bool   `gorm:"column:enabled;not null;default:false"`
	CredentialsJSON  string `gorm:"column:credentials_json;type:text"`
	OptionsJSON      string `gorm:"column:options_json;type:text"`
	DefaultDirectory string `gorm:"column:default_directory;type:text"`
	DefaultModel     string `gorm:"column:default_model;type:text"`
	PermissionPolicy string `gorm:"column:permission_policy;type:text;not null;default:'ask'"`
	GroupPolicy      string `gorm:"column:group_policy;type:text;not null;default:'mention'"`
	AllowFromJSON    string `gorm:"column:allow_from_json;type:text"`
	TimeCreated      int64  `gorm:"column:time_created"`
	TimeUpdated      int64  `gorm:"column:time_updated"`
}

// TableName returns the SQLite/SQL table name for IM gateway channels.
func (GatewayChannelModel) TableName() string { return "gateway_channels" }

// GatewayBindingModel persists one IM chat scope to PineCode session binding.
type GatewayBindingModel struct {
	ID                       string `gorm:"column:id;type:text;primaryKey"`
	ChannelID                string `gorm:"column:channel_id;type:text;not null;uniqueIndex:idx_gw_channel_scope"`
	ScopeKey                 string `gorm:"column:scope_key;type:text;not null;uniqueIndex:idx_gw_channel_scope"`
	ChatID                   string `gorm:"column:chat_id;type:text"`
	UserID                   string `gorm:"column:user_id;type:text"`
	ChatTitle                string `gorm:"column:chat_title;type:text"`
	SessionID                string `gorm:"column:session_id;type:text;index"`
	Directory                string `gorm:"column:directory;type:text"`
	PermissionPolicyOverride string `gorm:"column:permission_policy_override;type:text"`
	LastActiveAt             int64  `gorm:"column:last_active_at"`
}

// TableName returns the SQLite/SQL table name for IM gateway bindings.
func (GatewayBindingModel) TableName() string { return "gateway_bindings" }

// GatewayStore implements gateway.Store on top of GORM.
type GatewayStore struct {
	wdb func() *gorm.DB
	rdb func() *gorm.DB
}

// NewGatewayStore constructs a store backed by the given DB handles (or process globals when nil).
func NewGatewayStore(w, r *gorm.DB) *GatewayStore {
	return &GatewayStore{
		wdb: func() *gorm.DB {
			if w != nil {
				return w
			}
			return GetDB()
		},
		rdb: func() *gorm.DB {
			if r != nil {
				return r
			}
			if w != nil {
				return w
			}
			return GetReadDB()
		},
	}
}

func (s *GatewayStore) readDB() (*gorm.DB, error) {
	handle := s.rdb()
	if handle == nil {
		return nil, errors.New("database is not initialized")
	}
	return handle, nil
}

func (s *GatewayStore) writeDB() (*gorm.DB, error) {
	handle := s.wdb()
	if handle == nil {
		return nil, errors.New("database is not initialized")
	}
	return handle, nil
}

// ListChannels returns all configured gateway channels ordered by creation time.
func (s *GatewayStore) ListChannels() ([]gateway.ChannelConfig, error) {
	handle, err := s.readDB()
	if err != nil {
		return nil, err
	}
	var rows []GatewayChannelModel
	if err := handle.Order("time_created asc").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]gateway.ChannelConfig, 0, len(rows))
	for _, row := range rows {
		out = append(out, channelFromModel(row))
	}
	return out, nil
}

// GetChannel fetches one gateway channel by ID.
func (s *GatewayStore) GetChannel(id string) (*gateway.ChannelConfig, error) {
	handle, err := s.readDB()
	if err != nil {
		return nil, err
	}
	var row GatewayChannelModel
	if err := handle.Where("id = ?", id).First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, gateway.ErrChannelNotFound
		}
		return nil, err
	}
	cfg := channelFromModel(row)
	return &cfg, nil
}

// CreateChannel inserts a new gateway channel.
func (s *GatewayStore) CreateChannel(cfg *gateway.ChannelConfig) error {
	handle, err := s.writeDB()
	if err != nil {
		return err
	}
	row, err := channelToModel(*cfg)
	if err != nil {
		return err
	}
	return handle.Create(&row).Error
}

// UpdateChannel updates an existing gateway channel.
func (s *GatewayStore) UpdateChannel(cfg *gateway.ChannelConfig) error {
	handle, err := s.writeDB()
	if err != nil {
		return err
	}
	row, err := channelToModel(*cfg)
	if err != nil {
		return err
	}
	res := handle.Model(&GatewayChannelModel{}).Where("id = ?", cfg.ID).Select("*").Updates(&row)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gateway.ErrChannelNotFound
	}
	return nil
}

// DeleteChannel deletes a gateway channel by ID.
func (s *GatewayStore) DeleteChannel(id string) error {
	handle, err := s.writeDB()
	if err != nil {
		return err
	}
	res := handle.Where("id = ?", id).Delete(&GatewayChannelModel{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gateway.ErrChannelNotFound
	}
	return nil
}

// ListBindings lists bindings, optionally filtered by channelID.
func (s *GatewayStore) ListBindings(channelID string) ([]gateway.Binding, error) {
	handle, err := s.readDB()
	if err != nil {
		return nil, err
	}
	var rows []GatewayBindingModel
	q := handle.Order("last_active_at desc")
	if channelID != "" {
		q = q.Where("channel_id = ?", channelID)
	}
	if err := q.Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]gateway.Binding, 0, len(rows))
	for _, row := range rows {
		out = append(out, bindingFromModel(row))
	}
	return out, nil
}

// GetBinding fetches one binding by channel ID and scope key.
func (s *GatewayStore) GetBinding(channelID, scopeKey string) (*gateway.Binding, error) {
	handle, err := s.readDB()
	if err != nil {
		return nil, err
	}
	var row GatewayBindingModel
	if err := handle.Where("channel_id = ? AND scope_key = ?", channelID, scopeKey).First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, gateway.ErrBindingNotFound
		}
		return nil, err
	}
	b := bindingFromModel(row)
	return &b, nil
}

// GetBindingBySession returns all bindings pointing at sessionID.
func (s *GatewayStore) GetBindingBySession(sessionID string) ([]gateway.Binding, error) {
	handle, err := s.readDB()
	if err != nil {
		return nil, err
	}
	var rows []GatewayBindingModel
	if err := handle.Where("session_id = ?", sessionID).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]gateway.Binding, 0, len(rows))
	for _, row := range rows {
		out = append(out, bindingFromModel(row))
	}
	return out, nil
}

// UpsertBinding creates or updates a binding identified by (channel_id, scope_key).
func (s *GatewayStore) UpsertBinding(b *gateway.Binding) error {
	handle, err := s.writeDB()
	if err != nil {
		return err
	}
	if b.LastActiveAt == 0 {
		b.LastActiveAt = time.Now().UnixMilli()
	}
	var existing GatewayBindingModel
	err = handle.Where("channel_id = ? AND scope_key = ?", b.ChannelID, b.ScopeKey).First(&existing).Error
	if err == nil {
		b.ID = existing.ID
		row := bindingToModel(*b)
		return handle.Model(&GatewayBindingModel{}).Where("id = ?", existing.ID).Select("*").Updates(&row).Error
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	if b.ID == "" {
		b.ID = gateway.NewBindingID()
	}
	row := bindingToModel(*b)
	return handle.Create(&row).Error
}

// DeleteBinding removes one binding by ID.
func (s *GatewayStore) DeleteBinding(id string) error {
	handle, err := s.writeDB()
	if err != nil {
		return err
	}
	res := handle.Where("id = ?", id).Delete(&GatewayBindingModel{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gateway.ErrBindingNotFound
	}
	return nil
}

// DeleteBindingsByChannel removes every binding owned by channelID.
func (s *GatewayStore) DeleteBindingsByChannel(channelID string) error {
	handle, err := s.writeDB()
	if err != nil {
		return err
	}
	return handle.Where("channel_id = ?", channelID).Delete(&GatewayBindingModel{}).Error
}

func channelToModel(cfg gateway.ChannelConfig) (GatewayChannelModel, error) {
	credsBytes, err := json.Marshal(cfg.Credentials)
	if err != nil {
		return GatewayChannelModel{}, err
	}
	optsBytes, err := json.Marshal(cfg.Options)
	if err != nil {
		return GatewayChannelModel{}, err
	}
	allowBytes, err := json.Marshal(cfg.AllowFrom)
	if err != nil {
		return GatewayChannelModel{}, err
	}
	return GatewayChannelModel{
		ID:               cfg.ID,
		Name:             cfg.Name,
		Platform:         cfg.Platform,
		Enabled:          cfg.Enabled,
		CredentialsJSON:  string(credsBytes),
		OptionsJSON:      string(optsBytes),
		DefaultDirectory: cfg.DefaultDirectory,
		DefaultModel:     cfg.DefaultModel,
		PermissionPolicy: cfg.PermissionPolicy,
		GroupPolicy:      cfg.GroupPolicy,
		AllowFromJSON:    string(allowBytes),
		TimeCreated:      cfg.TimeCreated,
		TimeUpdated:      cfg.TimeUpdated,
	}, nil
}

func channelFromModel(row GatewayChannelModel) gateway.ChannelConfig {
	cfg := gateway.ChannelConfig{
		ID:               row.ID,
		Name:             row.Name,
		Platform:         row.Platform,
		Enabled:          row.Enabled,
		DefaultDirectory: row.DefaultDirectory,
		DefaultModel:     row.DefaultModel,
		PermissionPolicy: row.PermissionPolicy,
		GroupPolicy:      row.GroupPolicy,
		TimeCreated:      row.TimeCreated,
		TimeUpdated:      row.TimeUpdated,
	}
	if row.CredentialsJSON != "" {
		_ = json.Unmarshal([]byte(row.CredentialsJSON), &cfg.Credentials)
	}
	if row.OptionsJSON != "" {
		_ = json.Unmarshal([]byte(row.OptionsJSON), &cfg.Options)
	}
	if row.AllowFromJSON != "" {
		_ = json.Unmarshal([]byte(row.AllowFromJSON), &cfg.AllowFrom)
	}
	return cfg.Normalized()
}

func bindingToModel(b gateway.Binding) GatewayBindingModel {
	return GatewayBindingModel{
		ID:                       b.ID,
		ChannelID:                b.ChannelID,
		ScopeKey:                 b.ScopeKey,
		ChatID:                   b.ChatID,
		UserID:                   b.UserID,
		ChatTitle:                b.ChatTitle,
		SessionID:                b.SessionID,
		Directory:                b.Directory,
		PermissionPolicyOverride: b.PermissionPolicyOverride,
		LastActiveAt:             b.LastActiveAt,
	}
}

func bindingFromModel(row GatewayBindingModel) gateway.Binding {
	return gateway.Binding{
		ID:                       row.ID,
		ChannelID:                row.ChannelID,
		ScopeKey:                 row.ScopeKey,
		ChatID:                   row.ChatID,
		UserID:                   row.UserID,
		ChatTitle:                row.ChatTitle,
		SessionID:                row.SessionID,
		Directory:                row.Directory,
		PermissionPolicyOverride: row.PermissionPolicyOverride,
		LastActiveAt:             row.LastActiveAt,
	}
}
