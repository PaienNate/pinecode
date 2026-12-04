# OAuth 第三方登录指南

Auth Service 支持 OAuth 2.0 第三方登录，目前支持 GitHub 和 Google。

## 配置

在 `config.yaml` 中配置 OAuth 提供者：

```yaml
oauth:
  github:
    enabled: true
    client_id: "your-github-client-id"
    client_secret: "your-github-client-secret"
    redirect_url: "https://your-domain.com/oauth-callback.html"
  google:
    enabled: true
    client_id: "your-google-client-id"
    client_secret: "your-google-client-secret"
    redirect_url: "https://your-domain.com/oauth-callback.html"
```

## GitHub OAuth 配置步骤

1. 访问 [GitHub Developer Settings](https://github.com/settings/developers)
2. 点击 "New OAuth App"
3. 填写应用信息：
   - **Application name**: 你的应用名称
   - **Homepage URL**: 你的应用首页地址
   - **Authorization callback URL**: `https://your-domain.com/oauth-callback.html`
4. 创建后获取 `Client ID` 和 `Client Secret`

## Google OAuth 配置步骤

1. 访问 [Google Cloud Console](https://console.cloud.google.com/)
2. 创建新项目或选择现有项目
3. 进入 "API 和服务" > "凭据"
4. 点击 "创建凭据" > "OAuth 客户端 ID"
5. 选择应用类型为 "Web 应用"
6. 添加授权重定向 URI: `https://your-domain.com/oauth-callback.html`
7. 创建后获取 `Client ID` 和 `Client Secret`

## API 接口

### 获取支持的 OAuth 提供者

```http
GET /api/v1/oauth/providers
```

响应：
```json
{
  "providers": ["github", "google"]
}
```

### 获取授权 URL

```http
GET /api/v1/oauth/authorize/{provider}
```

参数：
- `provider`: OAuth 提供者名称 (github/google)

响应：
```json
{
  "url": "https://github.com/login/oauth/authorize?client_id=xxx&...",
  "state": "random-state-string"
}
```

### OAuth 回调

```http
POST /api/v1/oauth/callback/{provider}
Content-Type: application/json

{
  "code": "authorization-code",
  "state": "state-from-authorize"
}
```

响应：
```json
{
  "message": "登录成功",
  "token": "access-token",
  "user": {
    "id": "user-id",
    "username": "username",
    "nickname": "nickname",
    "avatar": "avatar-url"
  }
}
```

## 前端集成

### 方式一：使用内置页面

直接访问 `/index.html`，点击第三方登录按钮即可。

### 方式二：自定义集成

```javascript
// 1. 获取授权 URL
const response = await fetch('/api/v1/oauth/authorize/github');
const { url, state } = await response.json();

// 2. 保存 state 用于验证
localStorage.setItem('oauth_state', state);
localStorage.setItem('oauth_provider', 'github');

// 3. 跳转到授权页面
window.location.href = url;

// 4. 在回调页面处理
const params = new URLSearchParams(window.location.search);
const code = params.get('code');
const returnedState = params.get('state');
const savedState = localStorage.getItem('oauth_state');
const provider = localStorage.getItem('oauth_provider');

if (returnedState === savedState) {
  const res = await fetch(`/api/v1/oauth/callback/${provider}`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ code, state: returnedState })
  });

  const data = await res.json();
  if (res.ok) {
    localStorage.setItem('token', data.token);
    // 登录成功
  }
}
```

## SDK 使用

```go
import "auth/sdk/auth"

client := &auth.APIClient{
    Prefix: "http://localhost:4007/api/v1",
}

// 获取支持的提供者
code, providers := client.OAuthProviders()

// 获取授权 URL
code, authorize := client.OAuthAuthorize("github")
// 跳转到 authorize.URL

// 处理回调
code, result := client.OAuthCallback("github", authCode, state)
if code == 200 {
    // result.Token 是访问令牌
    // result.User 是用户信息
}
```

## 用户绑定

OAuth 登录会自动创建或绑定用户：

1. **首次登录**：自动创建新用户，用户名格式为 `{provider}_{provider_uid}` 或使用 OAuth 返回的用户名
2. **已绑定**：直接登录已绑定的用户账号
3. **用户名冲突**：自动添加数字后缀，如 `github_123_1`

## 数据库表

OAuth 绑定记录存储在 `auth_oauth_bindings` 表：

| 字段 | 类型 | 说明 |
|------|------|------|
| id | string | 主键 |
| user_id | string | 关联用户 ID |
| provider | string | 提供者名称 |
| provider_uid | string | 提供者用户 ID |
| username | string | OAuth 用户名 |
| email | string | OAuth 邮箱 |
| avatar | string | OAuth 头像 |
| access_token | string | OAuth 访问令牌 |
| refresh_token | string | OAuth 刷新令牌 |

## 安全注意事项

1. **State 验证**：必须验证回调中的 state 与请求时一致，防止 CSRF 攻击
2. **HTTPS**：生产环境必须使用 HTTPS
3. **Client Secret**：妥善保管，不要暴露在前端代码中
4. **Redirect URL**：必须与 OAuth 应用配置的回调地址完全一致
