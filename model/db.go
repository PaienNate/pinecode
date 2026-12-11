package model

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	_ "github.com/ncruces/go-sqlite3/embed" // 加载 SQLite WASM 二进制
	"github.com/ncruces/go-sqlite3/gormlite"
	"go.uber.org/zap"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"auth/utils"
)

var (
	// db 是写连接：单连接、immediate 事务，避免写锁升级死锁。
	db *gorm.DB
	// rdb 是读连接：多连接、deferred 事务，读不会与写争锁。
	// 非 SQLite 与内存库时它等于 db。
	rdb *gorm.DB
)

type StringPKBaseModel struct {
	ID        string         `gorm:"primary_key" json:"id"`
	CreatedAt time.Time      `json:"createdAt"`
	UpdatedAt time.Time      `json:"updatedAt"`
	DeletedAt gorm.DeletedAt `gorm:"index" json:"deletedAt"`
}

// DBInit 初始化数据库连接
func DBInit(config *utils.AppConfig) error {
	var err error
	if isSQLiteDSN(config.DSN) {
		db, rdb, err = openSQLiteHandles(sqlitePath(config.DSN), func(dsn string) (*gorm.DB, error) {
			return newGorm(gormlite.Open(dsn), config.DBLogLevel)
		})
		if err != nil {
			return fmt.Errorf("连接数据库失败: %w", err)
		}
		if err := applySQLiteFilePragmas(db); err != nil {
			return err
		}
	} else {
		db, err = openDB(config.DSN, config.DBLogLevel)
		if err != nil {
			return fmt.Errorf("连接数据库失败: %w", err)
		}
		rdb = db
	}

	if config.AutoMigrate {
		if err := autoMigrate(); err != nil {
			return err
		}
	}

	return nil
}

// openDB 根据 DSN 选择非 SQLite 数据库驱动（SQLite 由 DBInit 走 openSQLiteHandles）。
func openDB(dsn string, logLevel int) (*gorm.DB, error) {
	var dialector gorm.Dialector

	switch {
	case strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://"):
		dialector = postgres.Open(dsn)
	case strings.HasPrefix(dsn, "mysql://") || strings.Contains(dsn, "@tcp("):
		dsn = strings.TrimPrefix(dsn, "mysql://")
		dialector = mysql.Open(dsn)
	default:
		return nil, fmt.Errorf("无法识别的数据库类型: %s", dsn)
	}

	return newGorm(dialector, logLevel)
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

// isSQLiteDSN mirrors the detection openDB uses, so DBInit can route a SQLite
// database to the tuned read/write pair before opening anything.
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

// DatabaseLocation describes the database without printing connection credentials.
func DatabaseLocation(dsn string) string {
	if !isSQLiteDSN(dsn) {
		if strings.HasPrefix(dsn, "postgres") {
			return "PostgreSQL"
		}
		if strings.HasPrefix(dsn, "mysql://") || strings.Contains(dsn, "@tcp(") {
			return "MySQL"
		}
		return "外部数据库"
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

// DBClose 关闭数据库连接
func DBClose() {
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
