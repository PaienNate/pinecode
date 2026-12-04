package oauth_server

import "errors"

var (
	// 客户端相关错误
	ErrClientNotFound     = errors.New("oauth client not found")
	ErrClientDisabled     = errors.New("oauth client is disabled")
	ErrInvalidClientID    = errors.New("invalid client id")
	ErrInvalidSecret      = errors.New("invalid client secret")
	ErrClientAuthRequired = errors.New("client authentication or PKCE is required")
	ErrInvalidRedirectURI = errors.New("invalid redirect uri")
	ErrInvalidHomepageURL = errors.New("homepageUrl 必须是有效的 HTTP 或 HTTPS URL")
	ErrInvalidLogoURL     = errors.New("logoUrl 必须是有效的 HTTP 或 HTTPS URL")

	// 授权码相关错误
	ErrCodeNotFound     = errors.New("authorization code not found")
	ErrCodeExpired      = errors.New("authorization code expired")
	ErrCodeUsed         = errors.New("authorization code already used")
	ErrInvalidCode      = errors.New("invalid authorization code")
	ErrPKCERequired     = errors.New("PKCE code_challenge required")
	ErrPKCEVerifyFailed = errors.New("PKCE verification failed")

	// Token 相关错误
	ErrAccessTokenNotFound  = errors.New("access token not found")
	ErrAccessTokenExpired   = errors.New("access token expired")
	ErrRefreshTokenNotFound = errors.New("refresh token not found")
	ErrRefreshTokenExpired  = errors.New("refresh token expired")
	ErrRefreshTokenRevoked  = errors.New("refresh token revoked")
	ErrInvalidToken         = errors.New("invalid token")
	ErrUserDisabled         = errors.New("user disabled")

	// Scope 相关错误
	ErrInvalidScope = errors.New("invalid scope")

	// 其他错误
	ErrUserNotFound        = errors.New("user not found")
	ErrConsentNotFound     = errors.New("consent not found")
	ErrInvalidGrantType    = errors.New("invalid grant type")
	ErrInvalidResponseType = errors.New("invalid response type")
)
