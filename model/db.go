package model

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	_ "github.com/ncruces/go-sqlite3/embed" // 加载 SQLite WASM 二进制
	"github.com/ncruces/go-sqlite3/gormlite"
	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"auth/utils"
)

var (
	// db 是写连接：单连接、immediate 事务，避免写锁升级死锁。
	db *gorm.DB
	// rdb 是读连接：多连接、deferred 事务，读不会与写争锁。
	// 内存库时它等于 db。
	rdb *gorm.DB
)

type StringPKBaseModel struct {
	ID        string         `gorm:"primary_key" json:"id"`
	CreatedAt time.Time      `json:"createdAt"`
	UpdatedAt time.Time      `json:"updatedAt"`
	DeletedAt gorm.DeletedAt `gorm:"index" json:"deletedAt"`
}

// DBInit 初始化 SQLite 数据库连接
func DBInit(config *utils.AppConfig) error {
	if !isSQLiteDSN(config.DSN) {
		return fmt.Errorf("仅支持 SQLite 数据库，不支持外部数据库 DSN: %s", DatabaseLocation(config.DSN))
	}

	var err error
	db, rdb, err = openSQLiteHandles(sqlitePath(config.DSN), func(dsn string) (*gorm.DB, error) {
		return newGorm(gormlite.Open(dsn), config.DBLogLevel)
	})
	if err != nil {
		return fmt.Errorf("连接数据库失败: %w", err)
	}
	if err := applySQLiteFilePragmas(db); err != nil {
		return err
	}
	if err := initRedka(db, rdb); err != nil {
		DBClose()
		return err
	}

	if config.AutoMigrate {
		if err := autoMigrate(); err != nil {
			return err
		}
	}

	return nil
}

type gormLogWriter struct{}

func (gormLogWriter) Printf(format string, args ...any) {
	zap.L().Named("gorm").Sugar().Infof(strings.TrimSpace(format), args...)
}

// newGorm opens one handle with the project's logging settings.
func newGorm(dialector gorm.Dialector, logLevel int) (*gorm.DB, error) {
	gormLogger := logger.New(
		gormLogWriter{},
		logger.Config{
			IgnoreRecordNotFoundError: true,
			LogLevel:                  logger.LogLevel(logLevel),
		},
	)

	return gorm.Open(dialector, &gorm.Config{
		TranslateError: true,
		Logger:         gormLogger,
	})
}

// isSQLiteDSN rejects external database URLs (such as postgres:// or mysql://)
// so misconfigured DSNs fail loudly instead of creating a local file named after
// a URL containing credentials.
func isSQLiteDSN(dsn string) bool {
	switch {
	case strings.HasPrefix(dsn, "postgres://"), strings.HasPrefix(dsn, "postgresql://"):
		return false
	case strings.HasPrefix(dsn, "mysql://"), strings.Contains(dsn, "@tcp("):
		return false
	case strings.HasSuffix(dsn, ".db"), strings.HasPrefix(dsn, "file:"),
		strings.HasPrefix(dsn, ":memory:"), strings.HasPrefix(dsn, "sqlite://"):
		return true
	}
	return !strings.Contains(dsn, "://")
}

// DatabaseLocation describes the SQLite database without printing credentials.
func DatabaseLocation(dsn string) string {
	if !isSQLiteDSN(dsn) {
		return "不支持的外部数据库"
	}
	path := sqlitePath(dsn)
	if isMemoryPath(path) || strings.Contains(dsn, "mode=memory") {
		return "SQLite (内存)"
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "SQLite (路径不可解析)"
	}
	return absolute
}

// autoMigrate 自动迁移数据库表
func autoMigrate() error {
	models := []any{
		&UserModel{},
		&AccessTokenModel{},
		&ProjectModel{},
		&ManagedWorktree{},
		&TurnSnapshot{},
		&SessionModel{},
		&SessionEntryModel{}, &PromptOverrideModel{},
		&SessionInboxModel{},
		&ProviderModel{},
		&PermissionSavedModel{},
		&MCPServerStateModel{},
		&MCPTrustModel{},
		&GatewayChannelModel{},
		&GatewayBindingModel{},
		&TerminalRestoreModel{},
		&MemoryItemModel{},
		&MemoryProposalModel{},
		&MemoryRunModel{},
		&SSHFolderModel{},
		&SSHHostModel{},
		&RedisConnectionModel{},
	}

	for _, item := range models {
		if err := db.AutoMigrate(item); err != nil {
			return fmt.Errorf("自动迁移失败: %w", err)
		}
	}

	return nil
}

// GetDB 获取数据库连接
func GetDB() *gorm.DB {
	return db
}

// GetReadDB 获取读连接。SQLite 下它是同一文件的独立连接池（deferred 事务、
// 多连接），列表与详情这类只读查询应走这里，不会与写事务争锁。
func GetReadDB() *gorm.DB {
	if rdb != nil {
		return rdb
	}
	return db
}

// DBClose 关闭数据库连接与 Redka 后台清理任务
func DBClose() {
	// Redka.Close stops its background expiration ticker and closes the shared
	// rw/ro *sql.DB pools. Only fall back to closing GORM pools directly when
	// Redka was never initialized.
	if kvDB != nil {
		_ = kvDB.Close()
		kvDB, kvStore = nil, nil
		db, rdb = nil, nil
		return
	}
	handles := []*gorm.DB{db}
	if rdb != nil && rdb != db {
		handles = append(handles, rdb)
	}
	for _, handle := range handles {
		if handle == nil {
			continue
		}
		if sqlDB, err := handle.DB(); err == nil {
			_ = sqlDB.Close()
		}
	}
	db, rdb = nil, nil
}
