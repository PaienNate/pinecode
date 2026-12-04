# 安全 Review 修复报告

## 修复范围

本次处理用户认证、OAuth、附件权限、配置暴露和启动稳定性问题，并补充了关键路径测试。

## 主要修复

### 用户认证

- 普通用户 access token 统一使用 256 位随机值，数据库只保存 SHA-256 哈希。
- 删除旧 token 格式和灰度开关；token 刷新时直接轮换随机值。
- 禁用用户不能签发或继续使用 token。
- 修改密码、重置密码、禁用或删除用户时，同时撤销普通用户 token、OAuth access token 和 OAuth refresh token。
- 登录失败按用户名计数：15 分钟内失败 10 次后返回 429，成功登录后清除计数。
- 认证中间件不再从 URL query 读取 token。

### OAuth Server

- authorization code 换 token 时，必须通过 client secret 认证或使用 PKCE。
- refresh token 保留签发时的客户端认证要求，公共客户端可使用 PKCE 流程刷新。
- 禁用的 OAuth 客户端和用户不能签发、刷新或使用 token。
- client secret 使用常量时间比较。

### 附件权限

- 附件路由统一要求用户认证。
- 按 ID、ID 列表、rootId、parentId 的查询直接附加 `user_id` 条件。
- 确认、备注、扩展信息和删除操作直接附加 `user_id` 条件。
- `/file/{baseFn}/{fn}` 下载按文件哈希、大小和 `user_id` 验证归属。
- 保留原有上传和查询 URL，避免安全修复引入无关的 API 破坏。

### 邮箱与密码重置

- 邮箱统一转为小写并去除首尾空格，使用唯一的 `email_key` 处理大小写不敏感的唯一性。
- 密码重置链接只使用 `email.passwordResetUrl`，不再读取 `Host` 或 `X-Forwarded-*` 请求头。
- `email.passwordResetUrl` 必须是包含协议和主机名的绝对 URL。

### 配置与启动

- `/api/v1/config` 只返回公开字段。
- 配置读取、默认配置写入、数据库连接、SQLite PRAGMA、自动迁移和 HTTP 监听错误均显式返回。
- 内存日志写入增加互斥保护并修正默认容量裁剪。
- 移除 `SyncMap.UnmarshalJSON` 的调试输出。

## 兼容性影响

- 升级后，已有普通用户 access token 会失效，用户需要重新登录。
- OAuth Server 已签发的 token 不因普通用户 token 格式切换而失效；禁用、删除或修改密码等撤销操作除外。
- 启用密码重置功能时必须配置 `email.passwordResetUrl`。
- 依赖 query 参数传 token 的调用方需要改用 `Authorization: Bearer <token>` 或 `Authorization` Cookie。

## 验证

- 用户 token：验证随机生成、哈希落库、刷新轮换、旧 token 失效。
- 附件：验证跨用户查询、更新、删除和文件下载被隔离。
- 密码重置：验证未配置 URL 时拒绝生成链接，配置 URL 时安全追加 token。
- OAuth Server：验证 authorization code 的客户端认证/PKCE 要求，以及 refresh token 的认证要求。
