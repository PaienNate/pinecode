package oauth_server

import "time"

// ClientCreateRequest 创建 OAuth 客户端请求
type ClientCreateRequest struct {
	Name            string   `json:"name"`
	Description     string   `json:"description,omitempty"`
	HomepageURL     string   `json:"homepageUrl,omitempty"`
	LogoURL         string   `json:"logoUrl,omitempty"`
	RedirectURIs    []string `json:"redirectUris"`
	AllowedScopes   []string `json:"allowedScopes,omitempty"`
	Trusted         bool     `json:"trusted,omitempty"`
	AccessTokenTTL  int      `json:"accessTokenTtl,omitempty"`
	RefreshTokenTTL int      `json:"refreshTokenTtl,omitempty"`
}

// ClientCreateResponse 创建 OAuth 客户端响应
type ClientCreateResponse struct {
	ClientID     string `json:"clientId"`
	ClientSecret string `json:"clientSecret"` // 仅在创建时返回一次
}

// ClientDTO OAuth 客户端 DTO
type ClientDTO struct {
	ID              string    `json:"id"`
	Name            string    `json:"name"`
	Description     string    `json:"description"`
	HomepageURL     string    `json:"homepageUrl"`
	LogoURL         string    `json:"logoUrl"`
	ClientID        string    `json:"clientId"`
	RedirectURIs    []string  `json:"redirectUris"`
	AllowedScopes   []string  `json:"allowedScopes"`
	OwnerID         string    `json:"ownerId"`
	Enabled         bool      `json:"enabled"`
	Trusted         bool      `json:"trusted"`
	AccessTokenTTL  int       `json:"accessTokenTtl"`
	RefreshTokenTTL int       `json:"refreshTokenTtl"`
	CreatedAt       time.Time `json:"createdAt"`
	UpdatedAt       time.Time `json:"updatedAt"`
}

// ClientUpdateRequest 更新 OAuth 客户端请求
type ClientUpdateRequest struct {
	Name            *string   `json:"name,omitempty"`
	Description     *string   `json:"description,omitempty"`
	HomepageURL     *string   `json:"homepageUrl,omitempty"`
	LogoURL         *string   `json:"logoUrl,omitempty"`
	RedirectURIs    *[]string `json:"redirectUris,omitempty"`
	AllowedScopes   *[]string `json:"allowedScopes,omitempty"`
	Enabled         *bool     `json:"enabled,omitempty"`
	Trusted         *bool     `json:"trusted,omitempty"`
	AccessTokenTTL  *int      `json:"accessTokenTtl,omitempty"`
	RefreshTokenTTL *int      `json:"refreshTokenTtl,omitempty"`
}

// AuthorizeRequest 授权请求
type AuthorizeRequest struct {
	ResponseType        string `json:"response_type"`
	ClientID            string `json:"client_id"`
	RedirectURI         string `json:"redirect_uri"`
	Scope               string `json:"scope"`
	State               string `json:"state"`
	CodeChallenge       string `json:"code_challenge,omitempty"`
	CodeChallengeMethod string `json:"code_challenge_method,omitempty"`
}

// AuthorizeInfo 授权信息（用于显示授权页面）
type AuthorizeInfo struct {
	Client           *ClientDTO `json:"client"`
	RequestedScopes  []string   `json:"requestedScopes"`
	State            string     `json:"state"`
	RedirectURI      string     `json:"redirectUri"`
	AlreadyConsented bool       `json:"alreadyConsented"`
}

// TokenRequest Token 请求
type TokenRequest struct {
	GrantType    string `json:"grant_type"`
	Code         string `json:"code,omitempty"`
	RedirectURI  string `json:"redirect_uri,omitempty"`
	ClientID     string `json:"client_id,omitempty"`
	ClientSecret string `json:"client_secret,omitempty"`
	RefreshToken string `json:"refresh_token,omitempty"`
	CodeVerifier string `json:"code_verifier,omitempty"`
	Scope        string `json:"scope,omitempty"`
}

// TokenResponse Token 响应
type TokenResponse struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"`
	RefreshToken string `json:"refresh_token,omitempty"`
	Scope        string `json:"scope,omitempty"`
}

// OAuthUserInfoResponse 用户信息响应 (OpenID Connect)
type OAuthUserInfoResponse struct {
	Sub           string `json:"sub"`                      // 用户 ID
	Name          string `json:"name,omitempty"`           // 显示名称
	Picture       string `json:"picture,omitempty"`        // 头像 URL
	Email         string `json:"email,omitempty"`          // 邮箱
	EmailVerified bool   `json:"email_verified,omitempty"` // 邮箱是否已验证
}

// RevokeRequest 撤销 Token 请求
type RevokeRequest struct {
	Token         string `json:"token"`
	TokenTypeHint string `json:"token_type_hint,omitempty"` // access_token 或 refresh_token
	ClientID      string `json:"client_id"`
	ClientSecret  string `json:"client_secret"`
}
