# OAuth 认证示例

这个目录包含使用 `https://auth-api.sealdice.com/` OAuth 服务的简单示例。

## OAuth 接入申请表单填写说明

在填写 OAuth 接入申请时，需要配置以下信息：

### 1. 应用名称
- **填写**: 你的应用名称，例如 `我的测试应用`
- **说明**: 这是显示在用户授权页面的应用名称

### 2. 回调地址 Redirect URI
- **填写**: `http://localhost:8080/callback`
- **说明**: 
  - 这是用户授权后，服务端重定向回来的地址
  - 必须与示例代码中的 `REDIRECT_URI` 完全一致
  - 支持多个回调地址（每行一个或逗号分隔）
  - 生产环境应使用 HTTPS，例如 `https://yourdomain.com/oauth/callback`

### 3. 应用主页
- **填写**: `http://localhost:8080` 或你的实际网站地址
- **说明**: 显示在授权页面的应用链接

### 4. Logo URL
- **填写**: （可选）你的应用 Logo 图片地址
- **说明**: 显示在授权页面的应用图标

### 5. 描述
- **填写**: （可选）应用的用途说明

### 6. 允许的 Scopes
- **建议勾选**: `openid`, `profile`, `email`
- **说明**: 
  - `openid`: 基础身份验证（必选）
  - `profile`: 获取用户名、头像等基本信息
  - `email`: 获取用户邮箱地址

### 提交后会获得
- **Client ID**: 客户端标识，需要填写到示例代码中
- **Client Secret**: 客户端密钥，用于机密客户端验证

---

## 示例代码使用说明

### Python 版本

```bash
# 1. 修改 oauth_demo.py 中的配置
# CLIENT_ID = "your_client_id"
# CLIENT_SECRET = "your_client_secret"
# REDIRECT_URI = "http://localhost:8080/callback"

# 2. 运行脚本
python oauth_demo.py

# 3. 在浏览器中打开输出的授权 URL
# 4. 完成登录和授权
# 5. 查看终端输出的用户信息
```

### Go 版本

```bash
# 1. 修改 oauth_demo.go 中的配置
# const CLIENT_ID = "your_client_id"
# const CLIENT_SECRET = "your_client_secret"
# const REDIRECT_URI = "http://localhost:8080/callback"

# 2. 运行脚本
go run oauth_demo.go

# 3. 在浏览器中打开输出的授权 URL
# 4. 完成登录和授权
# 5. 查看终端输出的用户信息
```

---

## OAuth 认证流程

```
┌─────────────┐                                    ┌─────────────────┐
│   你的应用   │                                    │  OAuth 服务端   │
└──────┬──────┘                                    └────────┬────────┘
       │                                                   │
       │  1. 构建授权 URL（带 PKCE 参数）                     │
       │  用户浏览器访问: /oauth/authorize                   │
       │ ─────────────────────────────────────────────────>│
       │                                                   │
       │  2. 用户登录并同意授权                               │
       │                                                   │
       │  3. 重定向到回调地址，携带授权码                      │
       │  /callback?code=xxx&state=xxx                      │
       │ <─────────────────────────────────────────────────│
       │                                                   │
       │  4. 用授权码换取 Access Token                        │
       │  POST /oauth/token                                 │
       │ ─────────────────────────────────────────────────>│
       │                                                   │
       │  5. 返回 Token                                     │
       │  {access_token, refresh_token, expires_in}         │
       │ <─────────────────────────────────────────────────│
       │                                                   │
       │  6. 用 Access Token 获取用户信息                     │
       │  GET /oauth/userinfo                               │
       │ ─────────────────────────────────────────────────>│
       │                                                   │
       │  7. 返回用户信息                                    │
       │  {sub, name, email, ...}                           │
       │ <─────────────────────────────────────────────────│
       │                                                   │
```

---

## 相关端点

| 端点 | 说明 |
|------|------|
| `GET /oauth/authorize` | 授权端点，用户在此登录并同意授权 |
| `POST /oauth/token` | Token 端点，用授权码换取 Access Token |
| `GET /oauth/userinfo` | 用户信息端点，用 Access Token 获取用户信息 |
| `POST /oauth/revoke` | 撤销 Token |

---

## 安全建议

1. **使用 PKCE**: 示例代码已自动使用 PKCE（Proof Key for Code Exchange），增强公开客户端的安全性
2. **验证 State**: 示例代码会自动验证 state 参数，防止 CSRF 攻击
3. **保护 Client Secret**: 如果是 Web 应用，不要在客户端暴露 Client Secret
4. **使用 HTTPS**: 生产环境务必使用 HTTPS

---

## 返回的用户信息示例

```json
{
  "sub": "user_id_here",
  "name": "张三",
  "email": "zhangsan@example.com",
  "email_verified": true,
  "picture": "https://auth-api.sealdice.com/avatar/xxx.png"
}
```

- `sub`: 用户的唯一标识符
- `name`: 用户昵称或用户名
- `email`: 用户邮箱
- `email_verified`: 邮箱是否已验证
- `picture`: 用户头像 URL
