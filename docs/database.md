# 数据库配置指南

Auth Service 支持多种数据库，通过 `dsn` 配置项自动识别数据库类型。

## 支持的数据库

| 数据库 | DSN 格式 | 驱动 |
|--------|----------|------|
| SQLite | `./data/auth.db` 或 `file:./data/auth.db` | [ncruces/go-sqlite3](https://github.com/ncruces/go-sqlite3) (Pure Go, 基于 WASM) |
| PostgreSQL | `postgres://user:pass@host:5432/dbname` | pgx |
| MySQL | `user:pass@tcp(host:3306)/dbname` | go-sql-driver/mysql |

## SQLite (默认)

SQLite 是默认数据库，无需额外配置，适合单机部署。

```yaml
dsn: "./data/auth.db"
```

### 特性
- 零配置，开箱即用
- 数据存储在单个文件中
- 自动启用 WAL 模式提升并发性能
- 支持 Pure Go 和 CGO 两种编译模式

### 内存模式
```yaml
dsn: ":memory:"
```
适用于测试场景，数据不持久化。

## PostgreSQL

推荐用于生产环境，支持高并发和复杂查询。

```yaml
dsn: "postgres://username:password@localhost:5432/auth?sslmode=disable"
```

### 连接参数
- `sslmode`: disable, require, verify-ca, verify-full
- `timezone`: 时区设置，如 `Asia/Shanghai`

### 示例
```yaml
# 本地开发
dsn: "postgres://auth:secret@localhost:5432/auth?sslmode=disable"

# 生产环境 (启用 SSL)
dsn: "postgres://auth:secret@db.example.com:5432/auth?sslmode=require"
```

## MySQL

支持 MySQL 5.7+ 和 MariaDB。

```yaml
dsn: "username:password@tcp(localhost:3306)/auth?charset=utf8mb4&parseTime=True&loc=Local"
```

### 连接参数
- `charset`: 字符集，推荐 `utf8mb4`
- `parseTime`: 解析时间类型，必须为 `True`
- `loc`: 时区，如 `Local` 或 `Asia%2FShanghai`

### 示例
```yaml
dsn: "auth:secret@tcp(localhost:3306)/auth?charset=utf8mb4&parseTime=True&loc=Local"
```

## 环境变量

可以通过环境变量覆盖配置文件中的 DSN：

```bash
# 方式一
export DSN="postgres://user:pass@localhost:5432/auth"

# 方式二 (兼容 Heroku 等平台)
export DATABASE_URL="postgres://user:pass@localhost:5432/auth"
```

环境变量优先级高于配置文件。

## 数据库迁移

### 自动迁移

默认启用自动迁移，启动时自动创建/更新表结构：

```yaml
autoMigrate: true
```

### 日志级别

```yaml
# 1=Silent, 2=Error, 3=Warn, 4=Info
dbLogLevel: 2
```

开发环境可设为 `4` 查看所有 SQL 语句。

## 数据库表

| 表名 | 说明 |
|------|------|
| `auth_users` | 用户表 |
| `auth_access_tokens` | 访问令牌表 |
| `auth_oauth_bindings` | OAuth 绑定表 |

## 切换数据库

从 SQLite 迁移到 PostgreSQL：

1. 导出 SQLite 数据
2. 修改 `config.yaml` 中的 `dsn`
3. 重启服务，自动创建表结构
4. 导入数据

建议使用数据库迁移工具如 `pgloader` 进行数据迁移。
