package oauth_server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"auth/api/h"
	"auth/model"
	"auth/service/audit"
	oauthServer "auth/service/oauth_server"
	userService "auth/service/user"
	"auth/utils"
)

const (
	oauthTag  = "oauth-server-OAuth服务"
	oauthPath = "/oauth"
)

const ctxUserKey = "user"

// oauthResponseError 符合 RFC 6749 §5.2 的 OAuth2 错误响应
type oauthResponseError struct {
	status           int
	ErrCode          string `json:"error"`
	ErrorDescription string `json:"error_description,omitempty"`
}

func (e *oauthResponseError) GetStatus() int            { return e.status }
func (e *oauthResponseError) Error() string             { return e.ErrCode + ": " + e.ErrorDescription }
func (e *oauthResponseError) ContentType(string) string { return "application/json" }

func newOAuthError(status int, code, desc string) error {
	return &oauthResponseError{
		status:           status,
		ErrCode:          code,
		ErrorDescription: desc,
	}
}

// Register 注册 OAuth Server 路由
func Register(api huma.API, cfg *utils.AppConfig) {
	// 获取授权信息（用于显示授权页面）
	huma.Register(api, huma.Operation{
		Method:      http.MethodGet,
		Path:        oauthPath + "/authorize",
		Summary:     "获取授权信息",
		Description: "获取授权请求信息，用于显示授权页面",
		OperationID: "oauth-authorize-info",
		Tags:        []string{oauthTag},
		Middlewares: huma.Middlewares{h.HumaUserMiddleware},
	}, authorizeInfoHandler)

	// 处理用户授权决定
	huma.Register(api, huma.Operation{
		Method:      http.MethodPost,
		Path:        oauthPath + "/authorize",
		Summary:     "处理授权决定",
		Description: "用户同意或拒绝授权",
		OperationID: "oauth-authorize-decision",
		Tags:        []string{oauthTag},
		Middlewares: huma.Middlewares{h.HumaUserMiddleware},
	}, authorizeDecisionHandler)

	// Token 端点（兼容 RFC 6749 application/x-www-form-urlencoded + Basic Auth 以及 JSON）
	huma.Register(api, huma.Operation{
		Method:      http.MethodPost,
		Path:        oauthPath + "/token",
		Summary:     "获取 Token",
		Description: "使用授权码或刷新令牌获取 Access Token（支持 form-urlencoded/Basic Auth 与 JSON）",
		OperationID: "oauth-token",
		Tags:        []string{oauthTag},
	}, tokenHandler)

	// 用户信息端点（同时支持 GET 和 POST，符合 OIDC Core §5.3.1）
	huma.Register(api, huma.Operation{
		Method:      http.MethodGet,
		Path:        oauthPath + "/userinfo",
		Summary:     "获取用户信息",
		Description: "使用 Access Token 获取用户信息",
		OperationID: "oauth-userinfo",
		Tags:        []string{oauthTag},
	}, userinfoHandler)

	huma.Register(api, huma.Operation{
		Method:      http.MethodPost,
		Path:        oauthPath + "/userinfo",
		Summary:     "获取用户信息 (POST)",
		Description: "使用 Access Token 获取用户信息",
		OperationID: "oauth-userinfo-post",
		Tags:        []string{oauthTag},
	}, userinfoHandler)

	// 撤销 Token（兼容 RFC 7009 application/x-www-form-urlencoded + Basic Auth 以及 JSON）
	huma.Register(api, huma.Operation{
		Method:      http.MethodPost,
		Path:        oauthPath + "/revoke",
		Summary:     "撤销 Token",
		Description: "撤销 Access Token 或 Refresh Token（支持 form-urlencoded/Basic Auth 与 JSON）",
		OperationID: "oauth-revoke",
		Tags:        []string{oauthTag},
	}, revokeHandler)
}

func resolveClientScopes(client *model.OAuthClientModel, rawScope string) []string {
	requested := oauthServer.ParseScopes(rawScope)
	allowed := oauthServer.GetClientAllowedScopes(client)
	if len(allowed) > 0 {
		requested = oauthServer.FilterScopes(requested, allowed)
	}
	return requested
}

// ========== 授权端点 ==========

type authorizeInfoInput struct {
	ResponseType        string `query:"response_type" required:"true" doc:"响应类型，必须为 code"`
	ClientID            string `query:"client_id" required:"true" doc:"客户端 ID"`
	RedirectURI         string `query:"redirect_uri" required:"true" doc:"回调地址"`
	Scope               string `query:"scope" doc:"请求的权限范围"`
	State               string `query:"state" doc:"客户端状态"`
	CodeChallenge       string `query:"code_challenge" doc:"PKCE code_challenge"`
	CodeChallengeMethod string `query:"code_challenge_method" doc:"PKCE 方法 (S256/plain)"`
}

type authorizeInfoOutput struct {
	Body oauthServer.AuthorizeInfo
}

func authorizeInfoHandler(ctx context.Context, input *authorizeInfoInput) (*authorizeInfoOutput, error) {
	if input.ResponseType != "code" {
		return nil, huma.NewError(http.StatusBadRequest, "invalid response_type, must be 'code'")
	}

	client, err := oauthServer.GetClientByClientID(input.ClientID)
	if err != nil {
		return nil, huma.NewError(http.StatusBadRequest, "invalid client_id")
	}
	if !client.Enabled {
		return nil, huma.NewError(http.StatusBadRequest, "client is disabled")
	}
	if !oauthServer.ValidateRedirectURI(client, input.RedirectURI) {
		return nil, huma.NewError(http.StatusBadRequest, "invalid redirect_uri")
	}
	if !oauthServer.ValidateCodeChallengeMethod(input.CodeChallengeMethod) {
		return nil, huma.NewError(http.StatusBadRequest, "invalid code_challenge_method")
	}

	requestedScopes := resolveClientScopes(client, input.Scope)

	userModel := ctx.Value(ctxUserKey)
	u, ok := userModel.(*model.UserModel)
	if !ok || u == nil {
		return nil, huma.NewError(http.StatusUnauthorized, "未登录")
	}

	scopeStr := oauthServer.ScopesToString(requestedScopes)
	alreadyConsented := oauthServer.HasConsent(u.ID, client.ClientID, scopeStr)

	return &authorizeInfoOutput{
		Body: oauthServer.AuthorizeInfo{
			Client:           oauthServer.ToClientDTO(client),
			RequestedScopes:  requestedScopes,
			State:            input.State,
			RedirectURI:      input.RedirectURI,
			AlreadyConsented: alreadyConsented || client.Trusted,
		},
	}, nil
}

type authorizeDecisionBody struct {
	Approved            bool    `json:"approved" doc:"用户是否同意授权"`
	ClientID            string  `json:"client_id" doc:"客户端 ID"`
	RedirectURI         string  `json:"redirect_uri" doc:"回调地址"`
	Scope               *string `json:"scope,omitempty" doc:"授权范围"`
	State               *string `json:"state,omitempty" doc:"客户端状态"`
	CodeChallenge       *string `json:"code_challenge,omitempty" doc:"PKCE code_challenge"`
	CodeChallengeMethod *string `json:"code_challenge_method,omitempty" doc:"PKCE 方法"`
	RememberConsent     bool    `json:"remember_consent,omitempty" doc:"是否记住授权"`
}

type authorizeDecisionInput struct {
	Body authorizeDecisionBody
}

type authorizeDecisionOutput struct {
	Body struct {
		RedirectURL string `json:"redirect_url" doc:"重定向地址"`
	}
}

func authorizeDecisionHandler(ctx context.Context, input *authorizeDecisionInput) (*authorizeDecisionOutput, error) {
	userModel := ctx.Value(ctxUserKey)
	u, ok := userModel.(*model.UserModel)
	if !ok || u == nil {
		return nil, huma.NewError(http.StatusUnauthorized, "未登录")
	}
	ip, userAgent := h.GetClientIP(ctx), h.GetUserAgent(ctx)
	logFailure := func(reason string) {
		audit.LogFailure(u.ID, u.Username, audit.ActionOAuthAuthorize, "oauth_client", input.Body.ClientID, ip, userAgent, reason, nil)
	}

	client, err := oauthServer.GetClientByClientID(input.Body.ClientID)
	if err != nil {
		logFailure(err.Error())
		return nil, huma.NewError(http.StatusBadRequest, "invalid client_id")
	}
	if !client.Enabled {
		logFailure("client is disabled")
		return nil, huma.NewError(http.StatusBadRequest, "client is disabled")
	}
	if !oauthServer.ValidateRedirectURI(client, input.Body.RedirectURI) {
		logFailure("invalid redirect_uri")
		return nil, huma.NewError(http.StatusBadRequest, "invalid redirect_uri")
	}

	strVal := func(p *string) string {
		if p == nil {
			return ""
		}
		return *p
	}

	redirectURI := input.Body.RedirectURI
	state := strVal(input.Body.State)
	rawScope := strVal(input.Body.Scope)
	codeChallenge := strVal(input.Body.CodeChallenge)
	codeChallengeMethod := strVal(input.Body.CodeChallengeMethod)

	if !oauthServer.ValidateCodeChallengeMethod(codeChallengeMethod) {
		logFailure("invalid code_challenge_method")
		return nil, huma.NewError(http.StatusBadRequest, "invalid code_challenge_method")
	}

	if !input.Body.Approved {
		logFailure("user denied the request")
		redirectURL := buildRedirectURL(redirectURI, map[string]string{
			"error":             "access_denied",
			"error_description": "user denied the request",
			"state":             state,
		})
		return &authorizeDecisionOutput{
			Body: struct {
				RedirectURL string `json:"redirect_url" doc:"重定向地址"`
			}{RedirectURL: redirectURL},
		}, nil
	}

	// 与 GET /oauth/authorize 一致：强制按客户端 allowedScopes 过滤，防止 POST 绕过越权申请 scope
	grantedScope := oauthServer.ScopesToString(resolveClientScopes(client, rawScope))

	code, err := oauthServer.GenerateAuthorizationCode(
		client.ClientID,
		u.ID,
		redirectURI,
		grantedScope,
		state,
		codeChallenge,
		codeChallengeMethod,
	)
	if err != nil {
		logFailure(err.Error())
		return nil, huma.NewError(http.StatusInternalServerError, "failed to generate authorization code")
	}

	if input.Body.RememberConsent {
		_ = oauthServer.SaveConsent(u.ID, client.ClientID, grantedScope)
	}

	redirectURL := buildRedirectURL(redirectURI, map[string]string{
		"code":  code,
		"state": state,
	})
	audit.LogSuccess(u.ID, u.Username, audit.ActionOAuthAuthorize, "oauth_client", client.ClientID, ip, userAgent, nil)

	return &authorizeDecisionOutput{
		Body: struct {
			RedirectURL string `json:"redirect_url" doc:"重定向地址"`
		}{RedirectURL: redirectURL},
	}, nil
}

// ========== Token 端点 ==========

type tokenRequestPayload struct {
	GrantType    string `json:"grant_type"`
	Code         string `json:"code,omitempty"`
	RedirectURI  string `json:"redirect_uri,omitempty"`
	ClientID     string `json:"client_id,omitempty"`
	ClientSecret string `json:"client_secret,omitempty"`
	RefreshToken string `json:"refresh_token,omitempty"`
	CodeVerifier string `json:"code_verifier,omitempty"`
}

type tokenInput struct {
	ContentType   string `header:"Content-Type"`
	Authorization string `header:"Authorization"`
	RawBody       []byte
}

type tokenOutput struct {
	CacheControl string `header:"Cache-Control"`
	Pragma       string `header:"Pragma"`
	Body         oauthServer.TokenResponse
}

func tokenHandler(ctx context.Context, input *tokenInput) (*tokenOutput, error) {
	req, err := parseTokenRequest(input.ContentType, input.Authorization, input.RawBody)
	if err != nil {
		return nil, err
	}

	switch req.GrantType {
	case "authorization_code":
		return handleAuthorizationCodeGrant(req)
	case "refresh_token":
		return handleRefreshTokenGrant(req)
	default:
		return nil, newOAuthError(http.StatusBadRequest, "unsupported_grant_type", "unsupported grant_type")
	}
}

func handleAuthorizationCodeGrant(req *tokenRequestPayload) (*tokenOutput, error) {
	if req.Code == "" {
		return nil, newOAuthError(http.StatusBadRequest, "invalid_request", "code is required")
	}
	if req.ClientID == "" {
		return nil, newOAuthError(http.StatusBadRequest, "invalid_request", "client_id is required")
	}
	if req.RedirectURI == "" {
		return nil, newOAuthError(http.StatusBadRequest, "invalid_request", "redirect_uri is required")
	}

	client, err := oauthServer.GetClientByClientID(req.ClientID)
	if err != nil {
		return nil, newOAuthError(http.StatusUnauthorized, "invalid_client", "invalid client_id")
	}
	if !client.Enabled {
		return nil, newOAuthError(http.StatusUnauthorized, "invalid_client", "client is disabled")
	}

	clientAuthenticated := false
	if req.ClientSecret != "" {
		if !oauthServer.VerifyClientSecret(client, req.ClientSecret) {
			return nil, newOAuthError(http.StatusUnauthorized, "invalid_client", "invalid client_secret")
		}
		clientAuthenticated = true
	}

	authCode, err := oauthServer.ValidateAuthorizationCode(
		req.Code,
		req.ClientID,
		req.RedirectURI,
		req.CodeVerifier,
		clientAuthenticated,
	)
	if err != nil {
		return nil, newOAuthError(http.StatusBadRequest, "invalid_grant", err.Error())
	}

	tokenResp, err := oauthServer.GenerateTokenPair(client, authCode.UserID, authCode.Scope, clientAuthenticated)
	if err != nil {
		if errors.Is(err, oauthServer.ErrUserDisabled) {
			return nil, newOAuthError(http.StatusForbidden, "access_denied", err.Error())
		}
		return nil, newOAuthError(http.StatusInternalServerError, "server_error", "failed to generate token")
	}

	return &tokenOutput{
		CacheControl: "no-store",
		Pragma:       "no-cache",
		Body:         *tokenResp,
	}, nil
}

func handleRefreshTokenGrant(req *tokenRequestPayload) (*tokenOutput, error) {
	if req.RefreshToken == "" {
		return nil, newOAuthError(http.StatusBadRequest, "invalid_request", "refresh_token is required")
	}
	if req.ClientID == "" {
		return nil, newOAuthError(http.StatusBadRequest, "invalid_request", "client_id is required")
	}

	tokenResp, err := oauthServer.RefreshAccessToken(req.ClientID, req.ClientSecret, req.RefreshToken)
	if err != nil {
		switch {
		case errors.Is(err, oauthServer.ErrClientNotFound),
			errors.Is(err, oauthServer.ErrClientDisabled),
			errors.Is(err, oauthServer.ErrInvalidSecret),
			errors.Is(err, oauthServer.ErrClientAuthRequired):
			return nil, newOAuthError(http.StatusUnauthorized, "invalid_client", err.Error())
		case errors.Is(err, oauthServer.ErrUserDisabled):
			return nil, newOAuthError(http.StatusForbidden, "access_denied", err.Error())
		default:
			return nil, newOAuthError(http.StatusBadRequest, "invalid_grant", err.Error())
		}
	}

	return &tokenOutput{
		CacheControl: "no-store",
		Pragma:       "no-cache",
		Body:         *tokenResp,
	}, nil
}

// ========== 用户信息端点 ==========

type userinfoInput struct {
	Authorization string `header:"Authorization" doc:"Bearer Token"`
}

type userinfoOutput struct {
	Body oauthServer.OAuthUserInfoResponse
}

func userinfoHandler(ctx context.Context, input *userinfoInput) (*userinfoOutput, error) {
	token := GetBearerToken(input.Authorization)
	if token == "" {
		return nil, newOAuthError(http.StatusUnauthorized, "invalid_token", "missing access token")
	}

	user, scope, err := oauthServer.GetUserByAccessToken(token)
	if err != nil {
		return nil, newOAuthError(http.StatusUnauthorized, "invalid_token", "invalid access token")
	}

	scopes := oauthServer.ParseScopes(scope)
	resp := oauthServer.OAuthUserInfoResponse{
		Sub: user.ID,
	}

	if oauthServer.ScopeContains(scopes, oauthServer.ScopeProfile) {
		resp.Name = user.Nickname
		if resp.Name == "" {
			resp.Name = user.Username
		}
		resp.Picture = user.Avatar
	}

	if oauthServer.ScopeContains(scopes, oauthServer.ScopeEmail) {
		resp.Email = user.Email
		resp.EmailVerified = user.EmailVerified
	}

	return &userinfoOutput{Body: resp}, nil
}

// ========== 撤销 Token ==========

type revokeRequestPayload struct {
	Token         string `json:"token"`
	TokenTypeHint string `json:"token_type_hint,omitempty"`
	ClientID      string `json:"client_id,omitempty"`
	ClientSecret  string `json:"client_secret,omitempty"`
}

type revokeInput struct {
	ContentType   string `header:"Content-Type"`
	Authorization string `header:"Authorization"`
	RawBody       []byte
}

type revokeOutputBody struct {
	Success bool `json:"success"`
}

type revokeOutput struct {
	Body revokeOutputBody
}

func revokeHandler(ctx context.Context, input *revokeInput) (*revokeOutput, error) {
	req, err := parseRevokeRequest(input.ContentType, input.Authorization, input.RawBody)
	if err != nil {
		return nil, err
	}
	if req.Token == "" || req.ClientID == "" {
		return nil, newOAuthError(http.StatusBadRequest, "invalid_request", "token and client_id are required")
	}

	ip, userAgent := h.GetClientIP(ctx), h.GetUserAgent(ctx)
	err = oauthServer.RevokeToken(req.Token, req.ClientID, req.ClientSecret)
	if err != nil {
		audit.LogFailure("", "", audit.ActionOAuthRevoke, "oauth_client", req.ClientID, ip, userAgent, err.Error(), nil)
		if errors.Is(err, oauthServer.ErrClientNotFound) ||
			errors.Is(err, oauthServer.ErrClientDisabled) ||
			errors.Is(err, oauthServer.ErrInvalidSecret) ||
			errors.Is(err, oauthServer.ErrClientAuthRequired) {
			return nil, newOAuthError(http.StatusUnauthorized, "invalid_client", err.Error())
		}
		// RFC 7009: 即使 Token 无效也返回 200
		return &revokeOutput{Body: revokeOutputBody{Success: false}}, nil
	}

	audit.LogSuccess("", "", audit.ActionOAuthRevoke, "oauth_client", req.ClientID, ip, userAgent, nil)
	return &revokeOutput{Body: revokeOutputBody{Success: true}}, nil
}

// ========== 请求解析辅助（兼容 form-urlencoded / Basic Auth / JSON） ==========

func isJSONRequest(contentType string, rawBody []byte) bool {
	mediaType := strings.ToLower(strings.TrimSpace(strings.Split(contentType, ";")[0]))
	if mediaType == "application/json" || strings.HasSuffix(mediaType, "+json") {
		return true
	}
	if mediaType == "application/x-www-form-urlencoded" {
		return false
	}
	trimmed := strings.TrimSpace(string(rawBody))
	return strings.HasPrefix(trimmed, "{")
}

func parseBasicClientAuth(authHeader string) (clientID, clientSecret string, ok bool, err error) {
	trimmed := strings.TrimSpace(authHeader)
	if len(trimmed) < 6 || !strings.EqualFold(trimmed[:6], "Basic ") {
		return "", "", false, nil
	}
	decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(trimmed[6:]))
	if err != nil {
		return "", "", true, errors.New("malformed Basic Authorization header")
	}
	idRaw, secretRaw, hasColon := strings.Cut(string(decoded), ":")
	if !hasColon {
		return "", "", true, errors.New("malformed Basic Authorization header")
	}
	if v, e := url.QueryUnescape(idRaw); e == nil {
		idRaw = v
	}
	if v, e := url.QueryUnescape(secretRaw); e == nil {
		secretRaw = v
	}
	return idRaw, secretRaw, true, nil
}

func mergeClientAuth(authHeader string, bodyClientID, bodyClientSecret *string) error {
	basicID, basicSecret, hasBasic, err := parseBasicClientAuth(authHeader)
	if err != nil {
		return newOAuthError(http.StatusUnauthorized, "invalid_client", err.Error())
	}
	if !hasBasic {
		return nil
	}
	if *bodyClientID != "" && *bodyClientID != basicID {
		return newOAuthError(http.StatusBadRequest, "invalid_request", "conflicting client_id in Authorization header and body")
	}
	if *bodyClientSecret != "" && *bodyClientSecret != basicSecret {
		return newOAuthError(http.StatusBadRequest, "invalid_request", "conflicting client_secret in Authorization header and body")
	}
	*bodyClientID = basicID
	*bodyClientSecret = basicSecret
	return nil
}

func parseTokenRequest(contentType, authHeader string, rawBody []byte) (*tokenRequestPayload, error) {
	var req tokenRequestPayload
	if isJSONRequest(contentType, rawBody) {
		if err := json.Unmarshal(rawBody, &req); err != nil {
			return nil, newOAuthError(http.StatusBadRequest, "invalid_request", "invalid JSON request body")
		}
	} else {
		vals, err := url.ParseQuery(string(rawBody))
		if err != nil {
			return nil, newOAuthError(http.StatusBadRequest, "invalid_request", "invalid form-urlencoded request body")
		}
		req.GrantType = vals.Get("grant_type")
		req.Code = vals.Get("code")
		req.RedirectURI = vals.Get("redirect_uri")
		req.ClientID = vals.Get("client_id")
		req.ClientSecret = vals.Get("client_secret")
		req.RefreshToken = vals.Get("refresh_token")
		req.CodeVerifier = vals.Get("code_verifier")
	}
	if err := mergeClientAuth(authHeader, &req.ClientID, &req.ClientSecret); err != nil {
		return nil, err
	}
	return &req, nil
}

func parseRevokeRequest(contentType, authHeader string, rawBody []byte) (*revokeRequestPayload, error) {
	var req revokeRequestPayload
	if isJSONRequest(contentType, rawBody) {
		if err := json.Unmarshal(rawBody, &req); err != nil {
			return nil, newOAuthError(http.StatusBadRequest, "invalid_request", "invalid JSON request body")
		}
	} else {
		vals, err := url.ParseQuery(string(rawBody))
		if err != nil {
			return nil, newOAuthError(http.StatusBadRequest, "invalid_request", "invalid form-urlencoded request body")
		}
		req.Token = vals.Get("token")
		req.TokenTypeHint = vals.Get("token_type_hint")
		req.ClientID = vals.Get("client_id")
		req.ClientSecret = vals.Get("client_secret")
	}
	if err := mergeClientAuth(authHeader, &req.ClientID, &req.ClientSecret); err != nil {
		return nil, err
	}
	return &req, nil
}

// ========== 辅助函数 ==========

func buildRedirectURL(baseURL string, params map[string]string) string {
	u, err := url.Parse(baseURL)
	if err != nil {
		return baseURL
	}

	q := u.Query()
	for k, v := range params {
		if v != "" {
			q.Set(k, v)
		}
	}
	u.RawQuery = q.Encode()

	return u.String()
}

// GetBearerToken 从请求头获取 Bearer Token
func GetBearerToken(authorization string) string {
	trimmed := strings.TrimSpace(authorization)
	if trimmed == "" {
		return ""
	}
	if len(trimmed) >= 7 && strings.EqualFold(trimmed[:7], "Bearer ") {
		return strings.TrimSpace(trimmed[7:])
	}
	return trimmed
}

// OAuthTokenMiddleware OAuth Token 验证中间件
func OAuthTokenMiddleware(ctx huma.Context, next func(huma.Context)) {
	writeError := func(message string) {
		body, _ := json.Marshal(map[string]string{
			"error":             "invalid_token",
			"error_description": message,
		})
		ctx.SetStatus(http.StatusUnauthorized)
		ctx.SetHeader("Content-Type", "application/json")
		_, _ = ctx.BodyWriter().Write(body)
	}

	token := GetBearerToken(ctx.Header("Authorization"))
	if token == "" {
		writeError("missing access token")
		return
	}

	tokenModel, err := oauthServer.ValidateAccessToken(token)
	if err != nil {
		writeError(err.Error())
		return
	}

	user, err := userService.UserGet(tokenModel.UserID)
	if err != nil {
		writeError("user not found")
		return
	}
	if user.Disabled {
		writeError("user disabled")
		return
	}

	ctx = huma.WithValue(ctx, ctxUserKey, user)
	ctx = huma.WithValue(ctx, "oauth_scope", tokenModel.Scope)
	next(ctx)
}
