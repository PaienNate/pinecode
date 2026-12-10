package auth

import (
	"strconv"
	"time"

	"github.com/monaco-io/request"
)

type APIClient struct {
	Prefix string
	Token  string
}

// ========== 验证码相关 ==========

type CaptchaConfig struct {
	Enabled         bool `json:"enabled"`
	LoginEnabled    bool `json:"loginEnabled"`
	RegisterEnabled bool `json:"registerEnabled"`
}

type CaptchaResult struct {
	ID          string `json:"id"`
	ContentType string `json:"contentType"`
	Data        string `json:"data"`
}

func (client *APIClient) CaptchaConfig() (int, *CaptchaConfig) {
	req := request.Client{
		URL:    client.Prefix + "/captcha/config",
		Method: "GET",
	}
	var result CaptchaConfig
	resp := req.Send()
	resp.Scan(&result)
	return resp.Code(), &result
}

func (client *APIClient) CaptchaGenerate() (int, *CaptchaResult) {
	req := request.Client{
		URL:    client.Prefix + "/captcha/generate",
		Method: "GET",
	}
	var result CaptchaResult
	resp := req.Send()
	resp.Scan(&result)
	return resp.Code(), &result
}

// ========== OAuth 相关 ==========

type OAuthProviders struct {
	Providers []string `json:"providers"`
}

type OAuthAuthorize struct {
	URL   string `json:"url"`
	State string `json:"state"`
}

type OAuthCallback struct {
	Message string `json:"message"`
	Token   string `json:"token"`
	User    *User  `json:"user"`
}

func (client *APIClient) OAuthProviders() (int, *OAuthProviders) {
	req := request.Client{
		URL:    client.Prefix + "/oauth/providers",
		Method: "GET",
	}
	var result OAuthProviders
	resp := req.Send()
	resp.Scan(&result)
	return resp.Code(), &result
}

func (client *APIClient) OAuthAuthorize(provider string) (int, *OAuthAuthorize) {
	req := request.Client{
		URL:    client.Prefix + "/oauth/authorize/" + provider,
		Method: "GET",
	}
	var result OAuthAuthorize
	resp := req.Send()
	resp.Scan(&result)
	return resp.Code(), &result
}

func (client *APIClient) OAuthCallback(provider, code, state string) (int, *OAuthCallback) {
	req := request.Client{
		URL:    client.Prefix + "/oauth/callback/" + provider,
		Method: "POST",
		JSON: map[string]string{
			"code":  code,
			"state": state,
		},
	}
	var result OAuthCallback
	resp := req.Send()
	resp.Scan(&result)
	return resp.Code(), &result
}

// ========== OAuth 应用自助接入 ==========

// OAuthClient OAuth 应用信息（自助接入）
type OAuthClient struct {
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

// OAuthClientApplyRequest 申请 OAuth 接入请求参数
type OAuthClientApplyRequest struct {
	Name          string   `json:"name"`
	Description   string   `json:"description,omitempty"`
	HomepageURL   string   `json:"homepageUrl,omitempty"`
	LogoURL       string   `json:"logoUrl,omitempty"`
	RedirectURIs  []string `json:"redirectUris"`
	AllowedScopes []string `json:"allowedScopes,omitempty"`
}

// OAuthClientApplyResponse 申请 OAuth 接入返回（包含一次性密钥）
type OAuthClientApplyResponse struct {
	Client       *OAuthClient `json:"client"`
	ClientID     string       `json:"clientId"`
	ClientSecret string       `json:"clientSecret"`
}

// OAuthClientListResponse 我的 OAuth 应用列表返回
type OAuthClientListResponse struct {
	Items    []*OAuthClient `json:"items"`
	Total    int64          `json:"total"`
	Page     int            `json:"page"`
	PageSize int            `json:"pageSize"`
}

// OAuthClientList 获取当前用户的 OAuth 应用列表
func (client *APIClient) OAuthClientList(page, pageSize int) (int, *OAuthClientListResponse) {
	url := client.Prefix + "/oauth/clients?page=" + strconv.Itoa(page) + "&pageSize=" + strconv.Itoa(pageSize)
	req := request.Client{
		URL:    url,
		Method: "GET",
		Header: map[string]string{
			"Authorization": client.Token,
		},
	}
	var result OAuthClientListResponse
	resp := req.Send()
	resp.Scan(&result)
	return resp.Code(), &result
}

// OAuthClientApply 申请 OAuth 接入（创建 OAuth 应用）
func (client *APIClient) OAuthClientApply(input OAuthClientApplyRequest) (int, *OAuthClientApplyResponse) {
	req := request.Client{
		URL:    client.Prefix + "/oauth/clients",
		Method: "POST",
		Header: map[string]string{
			"Authorization": client.Token,
		},
		JSON: input,
	}
	var result OAuthClientApplyResponse
	resp := req.Send()
	resp.Scan(&result)
	return resp.Code(), &result
}

// ========== 用户认证 ==========

type AuthResult struct {
	Message string `json:"message"`
	Token   string `json:"token"`
	UserId  string `json:"userId,omitempty"`
}

// UserSignInInput 登录请求参数，Username 可填写用户名或已绑定邮箱
type UserSignInInput struct {
	Username  string
	Password  string
	CaptchaID string
	Captcha   string
}

func (client *APIClient) UserSignIn(input UserSignInInput) (int, *AuthResult) {
	body := map[string]string{
		"username": input.Username,
		"password": input.Password,
	}
	if input.CaptchaID != "" {
		body["captchaId"] = input.CaptchaID
		body["captcha"] = input.Captcha
	}

	req := request.Client{
		URL:    client.Prefix + "/user/signin",
		Method: "POST",
		JSON:   body,
	}
	var result AuthResult
	resp := req.Send()
	resp.Scan(&result)
	return resp.Code(), &result
}

// UserSignUpInput 注册请求参数
type UserSignUpInput struct {
	Username  string
	Password  string
	CaptchaID string
	Captcha   string
	Email     string // 邮箱（可选，如果配置了强制邮箱验证则必填）
	EmailCode string // 邮箱验证码（可选，如果配置了强制邮箱验证则必填）
}

func (client *APIClient) UserSignUp(input UserSignUpInput) (int, *AuthResult) {
	body := map[string]string{
		"username": input.Username,
		"password": input.Password,
	}
	if input.CaptchaID != "" {
		body["captchaId"] = input.CaptchaID
		body["captcha"] = input.Captcha
	}
	if input.Email != "" {
		body["email"] = input.Email
	}
	if input.EmailCode != "" {
		body["emailCode"] = input.EmailCode
	}

	req := request.Client{
		URL:    client.Prefix + "/user/signup",
		Method: "POST",
		JSON:   body,
	}
	var result AuthResult
	resp := req.Send()
	resp.Scan(&result)
	return resp.Code(), &result
}

func (client *APIClient) UserTokenRefresh() (int, *AuthResult) {
	req := request.Client{
		URL:    client.Prefix + "/user/token/refresh",
		Method: "POST",
		Header: map[string]string{
			"Authorization": client.Token,
		},
	}
	var result AuthResult
	resp := req.Send()
	resp.Scan(&result)
	return resp.Code(), &result
}

func (client *APIClient) UserChangePassword(oldPassword, newPassword string) (int, *AuthResult) {
	req := request.Client{
		URL:    client.Prefix + "/user/change-password",
		Method: "POST",
		Header: map[string]string{
			"Authorization": client.Token,
		},
		JSON: map[string]string{
			"password":    oldPassword,
			"passwordNew": newPassword,
		},
	}
	var result AuthResult
	resp := req.Send()
	resp.Scan(&result)
	return resp.Code(), &result
}

// ========== 用户信息 ==========

type TokenInfo struct {
	Exp int64 `json:"exp"`
	Now int64 `json:"now"`
}

type User struct {
	ID            string    `json:"id"`
	Username      string    `json:"username"`
	Nickname      string    `json:"nickname"`
	Avatar        string    `json:"avatar"`
	Email         string    `json:"email,omitempty"`
	EmailVerified bool      `json:"emailVerified"`
	IsAdmin       bool      `json:"isAdmin"`
	CreatedAt     time.Time `json:"createdAt"`
}

type UserInfoResult struct {
	User      *User      `json:"user"`
	TokenInfo *TokenInfo `json:"tokenInfo,omitempty"`
}

func (client *APIClient) UserInfo(detail bool) (int, *UserInfoResult) {
	url := client.Prefix + "/user/info"
	if detail {
		url += "?detail=true"
	}
	req := request.Client{
		URL:    url,
		Method: "GET",
		Header: map[string]string{
			"Authorization": client.Token,
		},
	}
	var result UserInfoResult
	resp := req.Send()
	resp.Scan(&result)
	return resp.Code(), &result
}

type UserUpdateInput struct {
	Nickname string
	Avatar   string
}

type UserUpdateResult struct {
	Item *User `json:"item"`
}

func (client *APIClient) UserInfoUpdate(input UserUpdateInput) (int, *UserUpdateResult) {
	req := request.Client{
		URL:    client.Prefix + "/user/info-update",
		Method: "POST",
		Header: map[string]string{
			"Authorization": client.Token,
		},
		JSON: map[string]string{
			"nickname": input.Nickname,
			"avatar":   input.Avatar,
		},
	}
	var result UserUpdateResult
	resp := req.Send()
	resp.Scan(&result)
	return resp.Code(), &result
}

// ========== 管理员接口 ==========

type AdminUserListResult struct {
	Items []*User `json:"items"`
	Total int64   `json:"total"`
	Page  int     `json:"page"`
	Size  int     `json:"size"`
}

func (client *APIClient) AdminUserList(page, size int) (int, *AdminUserListResult) {
	req := request.Client{
		URL:    client.Prefix + "/admin/user/list",
		Method: "GET",
		Header: map[string]string{
			"Authorization": client.Token,
		},
		Query: map[string]string{
			"page": strconv.Itoa(page),
			"size": strconv.Itoa(size),
		},
	}
	var result AdminUserListResult
	resp := req.Send()
	resp.Scan(&result)
	return resp.Code(), &result
}

func (client *APIClient) AdminUserGet(id string) (int, *UserUpdateResult) {
	req := request.Client{
		URL:    client.Prefix + "/admin/user/" + id,
		Method: "GET",
		Header: map[string]string{
			"Authorization": client.Token,
		},
	}
	var result UserUpdateResult
	resp := req.Send()
	resp.Scan(&result)
	return resp.Code(), &result
}

type AdminUserCreateInput struct {
	ID       string
	Username string
	Password string
	Nickname string
}

func (client *APIClient) AdminUserCreate(input AdminUserCreateInput) (int, *UserUpdateResult) {
	body := map[string]string{
		"username": input.Username,
		"password": input.Password,
	}
	if input.ID != "" {
		body["id"] = input.ID
	}
	if input.Nickname != "" {
		body["nickname"] = input.Nickname
	}

	req := request.Client{
		URL:    client.Prefix + "/admin/user/create",
		Method: "POST",
		Header: map[string]string{
			"Authorization": client.Token,
		},
		JSON: body,
	}
	var result UserUpdateResult
	resp := req.Send()
	resp.Scan(&result)
	return resp.Code(), &result
}

func (client *APIClient) AdminUserDelete(id string) (int, any) {
	req := request.Client{
		URL:    client.Prefix + "/admin/user/delete/" + id,
		Method: "POST",
		Header: map[string]string{
			"Authorization": client.Token,
		},
	}
	var result any
	resp := req.Send()
	resp.Scan(&result)
	return resp.Code(), result
}

type AdminPasswordResetResult struct {
	Message  string `json:"message"`
	Password string `json:"password"`
}

func (client *APIClient) AdminUserPasswordReset(id string) (int, *AdminPasswordResetResult) {
	req := request.Client{
		URL:    client.Prefix + "/admin/user/password-reset/" + id,
		Method: "POST",
		Header: map[string]string{
			"Authorization": client.Token,
		},
	}
	var result AdminPasswordResetResult
	resp := req.Send()
	resp.Scan(&result)
	return resp.Code(), &result
}

func (client *APIClient) AdminUserGrantAdmin(id string) (int, any) {
	req := request.Client{
		URL:    client.Prefix + "/admin/user/grant-admin/" + id,
		Method: "POST",
		Header: map[string]string{
			"Authorization": client.Token,
		},
	}
	var result any
	resp := req.Send()
	resp.Scan(&result)
	return resp.Code(), result
}

func (client *APIClient) AdminUserRevokeAdmin(id string) (int, any) {
	req := request.Client{
		URL:    client.Prefix + "/admin/user/revoke-admin/" + id,
		Method: "POST",
		Header: map[string]string{
			"Authorization": client.Token,
		},
	}
	var result any
	resp := req.Send()
	resp.Scan(&result)
	return resp.Code(), result
}

type AdminUserUpdateInput struct {
	Nickname string
	Avatar   string
	Disabled bool
}

func (client *APIClient) AdminUserUpdate(id string, input AdminUserUpdateInput) (int, *UserUpdateResult) {
	req := request.Client{
		URL:    client.Prefix + "/admin/user/" + id,
		Method: "PUT",
		Header: map[string]string{
			"Authorization": client.Token,
		},
		JSON: map[string]interface{}{
			"nickname": input.Nickname,
			"avatar":   input.Avatar,
			"disabled": input.Disabled,
		},
	}
	var result UserUpdateResult
	resp := req.Send()
	resp.Scan(&result)
	return resp.Code(), &result
}

// ========== 邮箱验证相关 ==========

type EmailConfig struct {
	Enabled             bool `json:"enabled"`
	EmailVerifyRequired bool `json:"emailVerifyRequired"`
}

type EmailSendCodeResult struct {
	Message       string `json:"message"`
	ExpireMinutes int    `json:"expireMinutes"`
}

type EmailBindResult struct {
	Message string `json:"message"`
	User    *User  `json:"user"`
}

// EmailConfig 获取邮箱配置
func (client *APIClient) EmailConfig() (int, *EmailConfig) {
	req := request.Client{
		URL:    client.Prefix + "/email/config",
		Method: "GET",
	}
	var result EmailConfig
	resp := req.Send()
	resp.Scan(&result)
	return resp.Code(), &result
}

// EmailSendCode 发送邮箱验证码
func (client *APIClient) EmailSendCode(email string) (int, *EmailSendCodeResult) {
	req := request.Client{
		URL:    client.Prefix + "/email/send-code",
		Method: "POST",
		JSON: map[string]string{
			"email": email,
		},
	}
	var result EmailSendCodeResult
	resp := req.Send()
	resp.Scan(&result)
	return resp.Code(), &result
}

// EmailBind 绑定邮箱（需要登录）
func (client *APIClient) EmailBind(email, code string) (int, *EmailBindResult) {
	req := request.Client{
		URL:    client.Prefix + "/email/bind",
		Method: "POST",
		Header: map[string]string{
			"Authorization": client.Token,
		},
		JSON: map[string]string{
			"email": email,
			"code":  code,
		},
	}
	var result EmailBindResult
	resp := req.Send()
	resp.Scan(&result)
	return resp.Code(), &result
}
