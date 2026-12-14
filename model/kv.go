package model

import (
	"errors"
	"fmt"
	"time"

	"github.com/nalgeon/redka"
	"gorm.io/gorm"

	"auth/internal/host/kvstore"
)

var (
	kvDB    *redka.DB
	kvStore kvstore.Store
)

// initRedka attaches Redka to the existing SQLite read/write *sql.DB pools so
// KV/TTL writes serialize through the same single-writer handle as GORM and
// reads share the WAL read pool without opening a second database file.
func initRedka(write, read *gorm.DB) error {
	rw, err := write.DB()
	if err != nil {
		return fmt.Errorf("获取 SQLite 写句柄失败: %w", err)
	}
	ro := rw
	if read != nil && read != write {
		ro, err = read.DB()
		if err != nil {
			return fmt.Errorf("获取 SQLite 读句柄失败: %w", err)
		}
	}

	r, err := redka.OpenDB(rw, ro, &redka.Options{
		DriverName: "sqlite3",
		// Empty non-nil map tells Redka not to overwrite sqlite.go's tuned PRAGMAs.
		Pragma: map[string]string{},
	})
	if err != nil {
		return fmt.Errorf("初始化 Redka KV 存储失败: %w", err)
	}

	// Restore sqlite.go's configured read pool ceiling in case Redka adjusted it.
	if ro != rw {
		size := sqliteReadPoolSize()
		ro.SetMaxOpenConns(size)
		ro.SetMaxIdleConns(sqliteReadPoolMaxIdle)
		ro.SetConnMaxIdleTime(sqliteReadConnIdleTime)
	}

	kvDB = r
	kvStore = NewRedkaStore(r)
	return nil
}

// GetKV returns the process-wide Redka-backed KV/TTL store initialized by DBInit.
// Returns nil if DBInit has not been called.
func GetKV() kvstore.Store {
	return kvStore
}

// GetRedka returns the underlying Redka database handle initialized by DBInit.
func GetRedka() *redka.DB {
	return kvDB
}

// RedkaStore adapts a *redka.DB to kvstore.Store.
type RedkaStore struct {
	db *redka.DB
}

// NewRedkaStore wraps an initialized *redka.DB as a kvstore.Store.
func NewRedkaStore(db *redka.DB) *RedkaStore {
	return &RedkaStore{db: db}
}

func (s *RedkaStore) Get(key string) ([]byte, bool, error) {
	if s == nil || s.db == nil {
		return nil, false, nil
	}
	val, err := s.db.Str().Get(key)
	if errors.Is(err, redka.ErrNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return val.Bytes(), true, nil
}

func (s *RedkaStore) Set(key string, value []byte, ttl time.Duration) error {
	if s == nil || s.db == nil {
		return nil
	}
	if ttl > 0 {
		return s.db.Str().SetExpire(key, value, ttl)
	}
	return s.db.Str().Set(key, value)
}

func (s *RedkaStore) SetNX(key string, value []byte, ttl time.Duration) (bool, error) {
	if s == nil || s.db == nil {
		return false, nil
	}
	cmd := s.db.Str().SetWith(key, value).IfNotExists()
	if ttl > 0 {
		cmd = cmd.TTL(ttl)
	}
	out, err := cmd.Run()
	if err != nil {
		return false, err
	}
	return out.Created, nil
}

func (s *RedkaStore) Incr(key string, delta int, ttl time.Duration) (int, error) {
	if s == nil || s.db == nil {
		return 0, nil
	}
	var val int
	err := s.db.Update(func(tx *redka.Tx) error {
		var incErr error
		val, incErr = tx.Str().Incr(key, delta)
		if incErr != nil {
			return incErr
		}
		if ttl > 0 {
			return tx.Key().Expire(key, ttl)
		}
		return nil
	})
	return val, err
}

func (s *RedkaStore) GetInt(key string) (int, bool, error) {
	if s == nil || s.db == nil {
		return 0, false, nil
	}
	val, err := s.db.Str().Get(key)
	if errors.Is(err, redka.ErrNotFound) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	n, err := val.Int()
	if err != nil {
		return 0, false, err
	}
	return n, true, nil
}

func (s *RedkaStore) Del(keys ...string) error {
	if s == nil || s.db == nil || len(keys) == 0 {
		return nil
	}
	_, err := s.db.Key().Delete(keys...)
	return err
}
