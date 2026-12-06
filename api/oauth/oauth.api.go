package oauth

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"auth/api/h"
	"auth/service/audit"
	oauthService "auth/service/oauth"
	userService "auth/service/user"
)

const (
	oauthTag      = "oauth-第三方登录"
	oauthPath     = "/api/v1/oauth"
	stateStoreMax = 10000
)

type oauthStateEntry struct {
	provider string
	expiry   time.Time
}

// state 存储（生产环境应使用 Redis）
var (
	stateStore = make(map[string]oauthStateEntry)
	stateMu    sync.RWMutex
)

func generateState(provider string) string {
	stateMu.Lock()
	defer stateMu.Unlock()

	now := time.Now()
	for state, entry := range stateStore {
		if !now.Before(entry.expiry) {
			delete(stateStore, state)
		}
	}
	if len(stateStore) >= stateStoreMax {
		return ""
	}

	var value [16]byte
	rand.Read(value[:])
	state := base64.URLEncoding.EncodeToString(value[:])
	stateStore[state] = oauthStateEntry{provider: provider, expiry: now.Add(10 * time.Minute)}
	return state
}

func validateState(provider, state string) bool {
	stateMu.Lock()
	defer stateMu.Unlock()

	entry, ok := stateStore[state]
	if !ok {
		return false
	}
	delete(stateStore, state)
	return entry.provider == provider && time.Now().Before(entry.expiry)
}

// Register 注册 OAuth 路由
func Register(api huma.API) {
	huma.Register(api, huma.Operation{
		Method:      http.MethodGet,
		Path:        oauthPath + "/providers",
		Summary:     "获取支持的 OAuth 提供者",
		Description: "获取当前启用的第三方登录提供者列表",
		OperationID: "oauth-providers",
		Tags:        []string{oauthTag},
	}, providersHandler)

	huma.Register(api, huma.Operation{
		Method:      http.MethodGet,
		Path:        oauthPath + "/authorize/{provider}",
		Summary:     "获取授权 URL",
		Description: "获取第三方登录的授权跳转地址",
		OperationID: "oauth-authorize",
		Tags:        []string{oauthTag},
	}, authorizeHandler)

	huma.Register(api, huma.Operation{
		Method:      http.MethodPost,
		Path:        oauthPath + "/callback/{provider}",
		Summary:     "OAuth 回调",
		Description: "处理第三方登录回调",
		OperationID: "oauth-callback",
		Tags:        []string{oauthTag},
	}, callbackHandler)
}

type providersOutput struct {
	Body struct {
		Providers []string `json:"providers" doc:"支持的提供者列表"`
	} `json:"body"`
}

func providersHandler(ctx context.Context, _ *struct{}) (*providersOutput, error) {
	return &providersOutput{
		Body: struct {
			Providers []string `json:"providers" doc:"支持的提供者列表"`
		}{
			Providers: oauthService.GetEnabledProviders(),
		},
	}, nil
}

type authorizeInput struct {
	Provider string `path:"provider" doc:"OAuth 提供者 (github, google)"`
}

type authorizeOutput struct {
	Body struct {
		URL   string `json:"url" doc:"授权跳转地址"`
		State string `json:"state" doc:"状态码"`
	} `json:"body"`
}

func authorizeHandler(ctx context.Context, input *authorizeInput) (*authorizeOutput, error) {
	provider, err := oauthService.GetProvider(input.Provider)
	if err != nil {
		return nil, huma.NewError(http.StatusBadRequest, "不支持的登录方式")
	}

	state := generateState(input.Provider)
	if state == "" {
		return nil, huma.NewError(http.StatusTooManyRequests, "授权请求过多，请稍后再试")
	}
	authURL := provider.GetAuthURL(state)

	return &authorizeOutput{
		Body: struct {
			URL   string `json:"url" doc:"授权跳转地址"`
			State string `json:"state" doc:"状态码"`
		}{
			URL:   authURL,
			State: state,
		},
	}, nil
}

type callbackInput struct {
	Provider string `path:"provider" doc:"OAuth 提供者"`
	Body     struct {
		Code  string `json:"code" doc:"授权码"`
		State string `json:"state" doc:"状态码"`
	}
}

type callbackOutput struct {
	Body struct {
		Message string               `json:"message"`
		Token   string               `json:"token"`
		User    *userService.UserDTO `json:"user"`
	} `json:"body"`
}

func callbackHandler(ctx context.Context, input *callbackInput) (*callbackOutput, error) {
	// 验证 state（并校验与 provider 绑定）
	if !validateState(input.Provider, input.Body.State) {
		return nil, huma.NewError(http.StatusBadRequest, "无效的请求状态")
	}

	provider, err := oauthService.GetProvider(input.Provider)
	if err != nil {
		return nil, huma.NewError(http.StatusBadRequest, "不支持的登录方式")
	}

	// 交换 token
	token, err := provider.Exchange(ctx, input.Body.Code)
	if err != nil {
		audit.LogFailure("", "", audit.ActionOAuthLogin, "oauth", input.Provider, h.GetClientIP(ctx), h.GetUserAgent(ctx), err.Error(), nil)
		return nil, huma.NewError(http.StatusBadRequest, "授权失败: "+err.Error())
	}

	// 获取用户信息
	userInfo, err := provider.GetUserInfo(ctx, token.AccessToken)
	if err != nil {
		audit.LogFailure("", "", audit.ActionOAuthLogin, "oauth", input.Provider, h.GetClientIP(ctx), h.GetUserAgent(ctx), err.Error(), nil)
		return nil, huma.NewError(http.StatusBadRequest, "获取用户信息失败: "+err.Error())
	}

	// 查找或创建用户
	user, accessToken, err := oauthService.FindOrCreateUser(ctx, input.Provider, userInfo, token)
	if err != nil {
		audit.LogFailure("", userInfo.Username, audit.ActionOAuthLogin, "oauth", input.Provider, h.GetClientIP(ctx), h.GetUserAgent(ctx), err.Error(), nil)
		if errors.Is(err, userService.ErrAccountDisabled) {
			return nil, huma.NewError(http.StatusForbidden, "账号已被禁用")
		}
		if errors.Is(err, oauthService.ErrRegistrationClosed) {
			return nil, huma.NewError(http.StatusForbidden, err.Error())
		}
		return nil, huma.NewError(http.StatusInternalServerError, "登录失败: "+err.Error())
	}

	audit.LogSuccess(user.ID, user.Username, audit.ActionOAuthLogin, "oauth", input.Provider, h.GetClientIP(ctx), h.GetUserAgent(ctx), map[string]string{
		"provider":    input.Provider,
		"providerUid": userInfo.ID,
	})

	return &callbackOutput{
		Body: struct {
			Message string               `json:"message"`
			Token   string               `json:"token"`
			User    *userService.UserDTO `json:"user"`
		}{
			Message: "登录成功",
			Token:   accessToken,
			User:    userService.ToUserDTO(user),
		},
	}, nil
}
