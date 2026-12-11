package model

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "github.com/ncruces/go-sqlite3/embed" // 加载 SQLite WASM 二进制
	"github.com/ncruces/go-sqlite3/gormlite"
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

type BaseModel struct {
	ID        uint64     `gorm:"primary_key;autoIncrement" json:"id"`
	CreatedAt time.Time  `json:"createdAt"`
	UpdatedAt time.Time  `json:"updatedAt"`
	DeletedAt *time.Time `sql:"index" json:"deletedAt"`
}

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
		db, rdb, err = openSQLiteHandles(sqlitePath(config.DSN), config.DBLogLevel, func(dsn string) (*gorm.DB, error) {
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

// openDB 根据 DSN 自动选择数据库驱动
func openDB(dsn string, logLevel int) (*gorm.DB, error) {
	var dialector gorm.Dialector
	var isSqlite bool

	switch {
	case strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://"):
		// PostgreSQL
		dialector = postgres.Open(dsn)
	case strings.HasPrefix(dsn, "mysql://") || strings.Contains(dsn, "@tcp("):
		// MySQL
		dsn = strings.TrimPrefix(dsn, "mysql://")
		dialector = mysql.Open(dsn)
	case strings.HasSuffix(dsn, ".db") || strings.HasPrefix(dsn, "file:") || strings.HasPrefix(dsn, ":memory:") || strings.HasPrefix(dsn, "sqlite://"):
		// SQLite (使用 ncruces/go-sqlite3)
		dsn = strings.TrimPrefix(dsn, "sqlite://")
		dialector = gormlite.Open(dsn)
		isSqlite = true
	default:
		// 默认当作 SQLite 文件路径
		if !strings.Contains(dsn, "://") {
			dialector = gormlite.Open(dsn)
			isSqlite = true
		} else {
			return nil, fmt.Errorf("无法识别的数据库类型: %s", dsn)
		}
	}

	gormDB, err := newGorm(dialector, logLevel)
	if err != nil {
		return nil, err
	}
	if isSqlite {
		if err := applySQLiteFilePragmas(gormDB); err != nil {
			return nil, err
		}
	}

	return gormDB, nil
}

// newGorm opens one handle with the project's logging settings.
func newGorm(dialector gorm.Dialector, logLevel int) (*gorm.DB, error) {
	gormLogger := logger.New(
		log.New(os.Stdout, "\r\n", log.LstdFlags),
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
		&OAuthBindingModel{},
		&OAuthProviderModel{},
		&AuditLogModel{},
		&Attachment{},
		&PasswordResetTokenModel{},
		&OAuthClientModel{},
		&OAuthAuthorizationCodeModel{},
		&OAuthAccessTokenModel{},
		&OAuthRefreshTokenModel{},
		&OAuthConsentModel{},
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

// AuditLogModel 审计日志
type AuditLogModel struct {
	ID         uint64    `gorm:"primary_key;autoIncrement" json:"id"`
	CreatedAt  time.Time `gorm:"index" json:"createdAt"`
	UserID     string    `gorm:"index" json:"userId"`          // 操作者ID (可为空，如登录失败)
	Username   string    `json:"username"`                     // 操作者用户名
	Action     string    `gorm:"index;not null" json:"action"` // 操作类型
	Resource   string    `json:"resource"`                     // 操作资源
	ResourceID string    `json:"resourceId"`                   // 资源ID
	Detail     string    `gorm:"type:text" json:"detail"`      // 详细信息 (JSON)
	IP         string    `json:"ip"`                           // 客户端IP
	UserAgent  string    `json:"userAgent"`                    // User-Agent
	Success    bool      `json:"success"`                      // 是否成功
	Error      string    `json:"error"`                        // 错误信息
}

func (*AuditLogModel) TableName() string {
	return "auth_audit_logs"
}

// OAuthProviderModel OAuth 提供者配置
type OAuthProviderModel struct {
	StringPKBaseModel
	Name         string `gorm:"uniqueIndex;not null" json:"name"` // github, google, etc.
	DisplayName  string `json:"displayName"`                      // 显示名称
	Enabled      bool   `gorm:"default:false" json:"enabled"`     // 是否启用
	ClientID     string `json:"clientId"`                         // OAuth Client ID
	ClientSecret string `json:"-"`                                // OAuth Client Secret (不返回给前端)
	RedirectURL  string `json:"redirectUrl"`                      // 回调地址
	Extra        string `json:"extra"`                            // 额外配置 (JSON)
}

func (*OAuthProviderModel) TableName() string {
	return "auth_oauth_providers"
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

// OAuthBindingModel OAuth 绑定记录
type OAuthBindingModel struct {
	StringPKBaseModel
	UserID       string `gorm:"not null;index" json:"userId"`
	Provider     string `gorm:"not null;uniqueIndex:idx_oauth_provider_uid" json:"provider"`
	ProviderUID  string `gorm:"not null;uniqueIndex:idx_oauth_provider_uid" json:"providerUid"`
	Username     string `json:"username"`
	Email        string `json:"email"`
	Avatar       string `json:"avatar"`
	AccessToken  string `json:"-"`
	RefreshToken string `json:"-"`
}

func (*OAuthBindingModel) TableName() string {
	return "auth_oauth_bindings"
}
