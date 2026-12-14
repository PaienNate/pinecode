package model

import (
	"context"
	"errors"

	"gorm.io/gorm"

	"auth/internal/workspace/redisbox"
)

// RedisConnectionModel persists one managed Redis connection, including
// server-side credentials (never serialized to JSON).
type RedisConnectionModel struct {
	ID                 string `gorm:"primaryKey;size:64"                                        json:"id"`
	Name               string `gorm:"size:128;not null"                                         json:"name"`
	Addr               string `gorm:"size:255;not null"                                         json:"addr"`
	Username           string `gorm:"size:128;not null;default:''"                              json:"username"`
	Password           string `gorm:"type:text;not null;default:''"                             json:"-"`
	DB                 int    `gorm:"not null;default:0"                                        json:"db"`
	UseTLS             bool   `gorm:"not null;default:false"                                    json:"useTls"`
	InsecureSkipVerify bool   `gorm:"not null;default:false"                                    json:"insecureSkipVerify"`
	AIPolicy           string `gorm:"size:32;not null;default:'ask-write'"                      json:"aiPolicy"`
	Note               string `gorm:"type:text;not null;default:''"                             json:"note"`
	CreatedAt          int64  `gorm:"column:created_at;autoCreateTime:false;not null;default:0" json:"createdAt"`
	UpdatedAt          int64  `gorm:"column:updated_at;autoUpdateTime:false;not null;default:0" json:"updatedAt"`
}

func (RedisConnectionModel) TableName() string {
	return "redis_connections"
}

// RedisStore implements redisbox.Store backed by PineCode's SQLite GORM handles.
type RedisStore struct {
	wdb *gorm.DB
	rdb *gorm.DB
}

// NewRedisStore creates a RedisStore using the provided write/read handles, or
// falls back to process-wide SQLite handles when nil.
func NewRedisStore(wdb, rdb *gorm.DB) *RedisStore {
	return &RedisStore{wdb: wdb, rdb: rdb}
}

func (s *RedisStore) writeDB() (*gorm.DB, error) {
	if s.wdb != nil {
		return s.wdb, nil
	}
	if handle := GetDB(); handle != nil {
		return handle, nil
	}
	return nil, redisbox.ErrStoreNotReady
}

func (s *RedisStore) readDB() (*gorm.DB, error) {
	if s.rdb != nil {
		return s.rdb, nil
	}
	if s.wdb != nil {
		return s.wdb, nil
	}
	if handle := GetReadDB(); handle != nil {
		return handle, nil
	}
	return nil, redisbox.ErrStoreNotReady
}

func (s *RedisStore) ListConnections(ctx context.Context) ([]redisbox.Connection, error) {
	handle, err := s.readDB()
	if err != nil {
		return nil, err
	}
	var rows []RedisConnectionModel
	if err := handle.WithContext(ctx).Order("created_at asc, name asc").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]redisbox.Connection, 0, len(rows))
	for _, r := range rows {
		out = append(out, redisConnFromModel(r))
	}
	return out, nil
}

func (s *RedisStore) GetConnection(ctx context.Context, id string) (redisbox.Connection, error) {
	handle, err := s.readDB()
	if err != nil {
		return redisbox.Connection{}, err
	}
	var row RedisConnectionModel
	if err := handle.WithContext(ctx).Where("id = ?", id).First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return redisbox.Connection{}, redisbox.ErrNotFound
		}
		return redisbox.Connection{}, err
	}
	return redisConnFromModel(row), nil
}

func (s *RedisStore) SaveConnection(ctx context.Context, c redisbox.Connection) error {
	handle, err := s.writeDB()
	if err != nil {
		return err
	}
	row := RedisConnectionModel{
		ID:                 c.ID,
		Name:               c.Name,
		Addr:               c.Addr,
		Username:           c.Username,
		Password:           c.Password,
		DB:                 c.EffectiveDB(),
		UseTLS:             c.UseTLS,
		InsecureSkipVerify: c.InsecureSkipVerify,
		AIPolicy:           string(c.EffectiveAIPolicy()),
		Note:               c.Note,
		CreatedAt:          c.CreatedAt,
		UpdatedAt:          c.UpdatedAt,
	}
	return handle.WithContext(ctx).Save(&row).Error
}

func (s *RedisStore) DeleteConnection(ctx context.Context, id string) error {
	handle, err := s.writeDB()
	if err != nil {
		return err
	}
	res := handle.WithContext(ctx).Delete(&RedisConnectionModel{}, "id = ?", id)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return redisbox.ErrNotFound
	}
	return nil
}

func redisConnFromModel(r RedisConnectionModel) redisbox.Connection {
	return redisbox.Connection{
		ID:                 r.ID,
		Name:               r.Name,
		Addr:               r.Addr,
		Username:           r.Username,
		Password:           r.Password,
		DB:                 r.DB,
		UseTLS:             r.UseTLS,
		InsecureSkipVerify: r.InsecureSkipVerify,
		AIPolicy:           redisbox.NormalizeAIPolicy(r.AIPolicy),
		Note:               r.Note,
		CreatedAt:          r.CreatedAt,
		UpdatedAt:          r.UpdatedAt,
	}
}
