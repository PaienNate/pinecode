package user

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"auth/api/h"
	"auth/service/captcha"
	userService "auth/service/user"
	"auth/utils"
)

const (
	userTag  = "user-用户"
	userPath = "/api/v1/user"
)

// Register 注册用户相关路由
func Register(api huma.API, _ *utils.AppConfig) {
	registerBrowserSession(api)

	huma.Register(api, huma.Operation{
		Method:      http.MethodPost,
		Path:        userPath + "/signin",
		Summary:     "用户登录",
		Description: "用户登录获取 token",
		OperationID: "user-signin",
		Tags:        []string{userTag},
	}, userSigninHandler)

	huma.Register(api, huma.Operation{
		Method:      http.MethodPost,
		Path:        userPath + "/signout",
		Summary:     "用户登出",
		OperationID: "user-signout",
		Tags:        []string{userTag},
		Middlewares: huma.Middlewares{h.HumaUserMiddleware},
	}, userSignoutHandler)

	huma.Register(api, huma.Operation{
		Method:      http.MethodPost,
		Path:        userPath + "/token/refresh",
		Summary:     "刷新 Token",
		Description: "刷新 access token 的过期时间",
		OperationID: "user-token-refresh",
		Tags:        []string{userTag},
		Middlewares: huma.Middlewares{h.HumaUserMiddleware},
	}, userTokenRefreshHandler)

	huma.Register(api, huma.Operation{
		Method:      http.MethodPost,
		Path:        userPath + "/change-password",
		Summary:     "修改密码",
		Description: "修改当前用户密码",
		OperationID: "user-change-password",
		Tags:        []string{userTag},
		Middlewares: huma.Middlewares{h.HumaUserMiddleware},
	}, userChangePasswordHandler)

	huma.Register(api, huma.Operation{
		Method:      http.MethodGet,
		Path:        userPath + "/info",
		Summary:     "获取当前用户信息",
		Description: "获取当前登录用户的详细信息",
		OperationID: "user-info",
		Tags:        []string{userTag},
		Middlewares: huma.Middlewares{withCookieMeta, h.HumaUserMiddleware},
	}, userInfoHandler)

	huma.Register(api, huma.Operation{
		Method:      http.MethodPost,
		Path:        userPath + "/info-update",
		Summary:     "更新当前用户信息",
		Description: "更新当前登录用户的信息",
		OperationID: "user-info-update",
		Tags:        []string{userTag},
		Middlewares: huma.Middlewares{h.HumaUserMiddleware},
	}, userInfoUpdateHandler)
}

// ========== 请求/响应结构 ==========

type signinInput struct {
	Body UserSigninRequest
}

type signinOutput struct {
	Body AuthResponse `json:"body"`
}

func userSigninHandler(ctx context.Context, input *signinInput) (*signinOutput, error) {
	ip := h.GetClientIP(ctx)
	if err := userService.CheckSigninAllowed(input.Body.Username, ip); err != nil {
		return nil, mapError(err)
	}

	// 验证码检查
	mgr := captcha.GetManager()
	if mgr.IsLoginEnabled() {
		if input.Body.CaptchaID == "" || input.Body.Captcha == "" {
			return nil, humanaError(http.StatusBadRequest, "请输入验证码")
		}
		if err := mgr.Verify(ctx, input.Body.CaptchaID, input.Body.Captcha); err != nil {
			if errors.Is(err, captcha.ErrCaptchaNotFound) {
				return nil, humanaError(http.StatusBadRequest, "验证码已过期，请刷新")
			}
			return nil, humanaError(http.StatusBadRequest, "验证码错误")
		}
	}

	user, err := userService.UserAuthenticate(input.Body.Username, input.Body.Password)
	if err != nil {
		userService.RecordSigninFailure(input.Body.Username, ip)
		return nil, mapError(err)
	}
	userService.RecordSigninSuccess(input.Body.Username, ip)

	// 允许同一账号多端并发登录：保留已有会话 Token，仅在修改密码、禁用或删除时全量吊销。
	token, err := userService.AccessTokenGenerate(user.ID)
	if err != nil {
		return nil, humanaError(http.StatusInternalServerError, "生成 token 失败")
	}

	return &signinOutput{
		Body: AuthResponse{
			Message: "登录成功",
			Token:   token,
		},
	}, nil
}

func userSignoutHandler(ctx context.Context, _ *struct{}) (*h.MessageResponse, error) {
	user := h.GetUserInfo(ctx)
	if user == nil || user.AccessToken == nil {
		return nil, humanaError(http.StatusUnauthorized, "未检测到登录状态")
	}
	if err := userService.AccessTokenDeleteByID(user.AccessToken.ID); err != nil {
		return nil, mapError(err)
	}
	return h.NewMessageResponse("已登出"), nil
}

type tokenRefreshInput struct{}

type tokenRefreshOutput struct {
	Body AuthResponse `json:"body"`
}

func userTokenRefreshHandler(ctx context.Context, input *tokenRefreshInput) (*tokenRefreshOutput, error) {
	user := h.GetUserInfo(ctx)
	if user == nil {
		return nil, humanaError(http.StatusUnauthorized, "未检测到登录状态")
	}

	if user.AccessToken == nil {
		return nil, humanaError(http.StatusBadRequest, "无效的 token")
	}

	token, err := userService.AccessTokenRefresh(user.AccessToken.ID)
	if err != nil {
		return nil, mapError(err)
	}

	return &tokenRefreshOutput{
		Body: AuthResponse{
			Message: "已刷新",
			Token:   token,
		},
	}, nil
}

type changePasswordInput struct {
	Body UserChangePasswordRequest
}

type changePasswordOutput struct {
	Body AuthResponse `json:"body"`
}

func userChangePasswordHandler(ctx context.Context, input *changePasswordInput) (*changePasswordOutput, error) {
	user := h.GetUserInfo(ctx)
	if user == nil {
		return nil, humanaError(http.StatusUnauthorized, "未检测到登录状态")
	}

	// 验证旧密码
	if _, err := userService.UserAuthenticate(user.Username, input.Body.Password); err != nil {
		return nil, humanaError(http.StatusBadRequest, "旧密码错误")
	}

	// 更新密码
	if err := userService.UserUpdatePassword(user.ID, input.Body.PasswordNew); err != nil {
		return nil, mapError(err)
	}

	// 删除所有旧 token
	if err := userService.AccessTokenDeleteAllByUserID(user.ID); err != nil {
		return nil, humanaError(http.StatusInternalServerError, err.Error())
	}

	// 生成新 token
	token, err := userService.AccessTokenGenerate(user.ID)
	if err != nil {
		return nil, humanaError(http.StatusInternalServerError, "生成 token 失败")
	}

	return &changePasswordOutput{
		Body: AuthResponse{
			Message: "密码修改成功",
			Token:   token,
		},
	}, nil
}

type infoInput struct {
	Detail bool `query:"detail" doc:"是否返回详细信息"`
}

type infoOutput struct {
	SetCookie string           `header:"Set-Cookie,omitempty"`
	Body      UserInfoResponse `json:"body"`
}

func userInfoHandler(ctx context.Context, input *infoInput) (*infoOutput, error) {
	user := h.GetUserInfo(ctx)
	if user == nil {
		return nil, humanaError(http.StatusUnauthorized, "未检测到登录状态")
	}

	// 刷新用户信息
	refreshed, err := userService.UserGet(user.ID)
	if err != nil {
		return nil, mapError(err)
	}

	resp := &infoOutput{
		Body: UserInfoResponse{
			User: userService.ToUserDTO(refreshed),
		},
	}

	if user.AccessToken != nil {
		// 剩余有效期不足一半时自动滑动续期，避免活跃用户 15 天后被静默踢出。
		if time.Until(user.AccessToken.ExpiredAt) < userService.AccessTokenTTL/2 {
			if err := userService.AccessTokenExtend(user.AccessToken.ID, userService.AccessTokenTTL); err == nil {
				user.AccessToken.ExpiredAt = time.Now().Add(userService.AccessTokenTTL)
				hasCookie, _ := ctx.Value(cookiePresentKey{}).(bool)
				if rawToken := h.GetToken(ctx); hasCookie && rawToken != "" {
					secure, _ := ctx.Value(cookieTransportKey{}).(bool)
					c := http.Cookie{ //nolint:gosec // HttpOnly, Secure and SameSite are all set
						Name:     "Authorization",
						Value:    rawToken,
						Path:     "/",
						HttpOnly: true,
						Secure:   secure,
						SameSite: http.SameSiteLaxMode,
						MaxAge:   int(userService.AccessTokenTTL / time.Second),
						Expires:  user.AccessToken.ExpiredAt,
					}
					resp.SetCookie = c.String()
				}
			}
		}
		if input.Detail {
			resp.Body.TokenInfo = &TokenInfo{
				ExpiredAt: user.AccessToken.ExpiredAt.Unix(),
				Now:       time.Now().Unix(),
			}
		}
	}

	return resp, nil
}

type updateInfoInput struct {
	Body UserInfoUpdateRequest
}

type updateInfoOutput struct {
	Body UserResponse `json:"body"`
}

func userInfoUpdateHandler(ctx context.Context, input *updateInfoInput) (*updateInfoOutput, error) {
	user := h.GetUserInfo(ctx)
	if user == nil {
		return nil, humanaError(http.StatusUnauthorized, "未检测到登录状态")
	}

	updated, err := userService.UserUpdateInfo(user.ID, input.Body.Nickname, input.Body.Avatar)
	if err != nil {
		return nil, mapError(err)
	}

	return &updateInfoOutput{
		Body: UserResponse{Item: userService.ToUserDTO(updated)},
	}, nil
}

// ========== 错误处理 ==========

func mapError(err error) error {
	switch {
	case errors.Is(err, userService.ErrLastAdmin):
		return huma.NewError(http.StatusConflict, "不能移除最后一个可用管理员")
	case errors.Is(err, userService.ErrInvalidCredentials):
		return huma.NewError(http.StatusBadRequest, "用户名或密码错误")
	case errors.Is(err, userService.ErrUsernameTaken):
		return huma.NewError(http.StatusConflict, "用户名已存在")
	case errors.Is(err, userService.ErrUserNotFound):
		return huma.NewError(http.StatusNotFound, "用户不存在")
	case errors.Is(err, userService.ErrInvalidToken):
		return huma.NewError(http.StatusBadRequest, "认证凭证无效")
	case errors.Is(err, userService.ErrTokenExpired):
		return huma.NewError(http.StatusBadRequest, "认证凭证已过期")
	case errors.Is(err, userService.ErrAccountDisabled):
		return huma.NewError(http.StatusForbidden, "账号已被禁用")
	case errors.Is(err, userService.ErrEmailTaken):
		return huma.NewError(http.StatusConflict, "邮箱已存在")
	case errors.Is(err, userService.ErrTooManyRequests):
		return huma.NewError(http.StatusTooManyRequests, "尝试次数过多，请稍后再试")
	case errors.Is(err, userService.ErrInvalidUsername):
		return huma.NewError(http.StatusBadRequest, "用户名格式不正确（仅允许字母、数字、汉字、下划线、连字符，连字符不能在开头或结尾，纯数字至少4位，纯汉字至少2位，其他至少3位）")
	case errors.Is(err, userService.ErrInvalidAvatarURL):
		return huma.NewError(http.StatusBadRequest, err.Error())
	default:
		return huma.NewError(http.StatusInternalServerError, err.Error())
	}
}

func humanaError(code int, message string) error {
	return huma.NewError(code, message)
}
