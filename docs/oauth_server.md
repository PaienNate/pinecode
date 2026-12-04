# OAuth Server（对外作为 OAuth Provider）接入指南

本项目除了支持 **GitHub/Google 第三方登录**（我们作为 OAuth Client）以外，还内置了一个 **OAuth Server**，用于让第三方系统通过“我们的账号体系”完成登录授权（我们作为 OAuth Provider）。

## 1. 关键端点

- **授权端点（Authorize）**：`GET /oauth/authorize`
  - 浏览器访问时会自动跳转到内置授权页面：`/oauth-authorize.html`
- **Token 端点**：`POST /oauth/token`
- **用户信息端点（UserInfo）**：`GET /oauth/userinfo`、`POST /oauth/userinfo`
- **撤销端点（Revoke）**：`POST /oauth/revoke`

> 说明：`/oauth/token` 和 `/oauth/revoke` 同时兼容标准 `application/x-www-form-urlencoded`（支持 `Authorization: Basic` 客户端认证）以及 `application/json`。

## 2. 管理：创建 OAuth 应用（Client）

你需要先为第三方系统创建一个 OAuth 应用，获得 `client_id` / `client_secret`。

### 方式一：使用内置 Admin 界面（推荐）

1. 访问 `http(s)://<你的域名>/admin.html`
2. 输入 `config.yaml` 里的 `adminTokens`（Admin Token）
3. 切换到 **OAuth 应用** 标签页
4. 点击 **创建应用**
5. 保存创建返回的 `clientId/clientSecret`（`clientSecret` 只会显示一次）

### 方式二：调用管理 API

- 列表：`GET /api/v1/admin/oauth/clients?page=1&pageSize=20`
- 创建：`POST /api/v1/admin/oauth/clients`
- 更新：`POST /api/v1/admin/oauth/clients/{id}/update`
- 删除：`POST /api/v1/admin/oauth/clients/{id}/delete`
- 重新生成密钥：`POST /api/v1/admin/oauth/clients/{id}/regenerate-secret`

所有管理 API 都需要在 Header 带上管理员 Token：

```
Authorization: <admin-token>
```

## 3. 第三方系统接入流程（授权码模式 + PKCE）

### Step 1：跳转到授权端点

第三方系统将用户重定向到：

```
GET /oauth/authorize
  ?response_type=code
  &client_id=xxxx
  &redirect_uri=https%3A%2F%2Fclient.example.com%2Fcallback
  &scope=openid%20profile%20email
  &state=xxx
  &code_challenge=xxx
  &code_challenge_method=S256
```

用户会在我们的页面完成：

1. 登录（如未登录）
2. 授权确认（同意/拒绝）
3. 浏览器自动跳回 `redirect_uri`，并携带 `code/state`

### Step 2：用 code 换 token

请求：

```http
POST /oauth/token
Content-Type: application/json

{
  "grant_type": "authorization_code",
  "code": "授权码",
  "redirect_uri": "https://client.example.com/callback",
  "client_id": "client_id",
  "client_secret": "client_secret（可选；如果是纯 PKCE 公共客户端可不传）",
  "code_verifier": "PKCE code_verifier"
}
```

响应（示例）：

```json
{
  "access_token": "xxx",
  "token_type": "Bearer",
  "expires_in": 3600,
  "refresh_token": "yyy",
  "scope": "openid profile email"
}
```

### Step 3：获取用户信息

```http
GET /oauth/userinfo
Authorization: Bearer <access_token>
```

根据 scope 不同，返回字段不同（示例）：

```json
{
  "sub": "user-id",
  "name": "nickname-or-username",
  "picture": "https://...",
  "email": "xx@xx.com",
  "email_verified": true
}
```

### Step 4：刷新 token（可选）

```http
POST /oauth/token
Content-Type: application/json

{
  "grant_type": "refresh_token",
  "refresh_token": "yyy",
  "client_id": "client_id",
  "client_secret": "client_secret"
}
```

### Step 5：撤销 token（可选）

```http
POST /oauth/revoke
Content-Type: application/json

{
  "token": "xxx-or-yyy",
  "token_type_hint": "access_token",
  "client_id": "client_id",
  "client_secret": "client_secret"
}
```

## 4. Scopes 说明

- `openid`：基础身份（返回 `sub`）
- `profile`：用户资料（返回 `name/picture`）
- `email`：邮箱信息（返回 `email/email_verified`）

## 5. 注意事项

1. **redirect_uri 严格匹配**：必须与创建 OAuth 应用时配置的 Redirect URIs 完全一致。
2. **HTTPS**：生产环境建议全链路使用 HTTPS。
3. **client_secret**：只会在创建/重置时返回明文一次，请妥善保存。
4. **PKCE**：建议客户端使用 `S256`。

