package user

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humagin"

	"auth/api/h"
	"auth/service/audit"
	userService "auth/service/user"
)

func registerBrowserSession(api huma.API) {
	sameOrigin := func(ctx huma.Context, next func(huma.Context)) {
		r := humagin.Unwrap(ctx).Request
		if !h.SameOrigin(r) {
			_ = huma.WriteErr(api, ctx, http.StatusForbidden, "request origin is not trusted")
			return
		}
		next(contextWithCookieTransport(ctx, r))
	}
	op := huma.Operation{Method: http.MethodPost, Path: userPath + "/browser-session", OperationID: "user-browser-signin", Middlewares: huma.Middlewares{sameOrigin}}
	huma.Register(api, op, browserSignin)
	bootstrapOp := huma.Operation{Method: http.MethodPost, Path: userPath + "/bootstrap", OperationID: "user-bootstrap", Summary: "首次初始化账号", Middlewares: huma.Middlewares{sameOrigin}}
	huma.Register(api, bootstrapOp, browserBootstrap)
	op.Method, op.OperationID = http.MethodDelete, "user-browser-signout"
	op.Middlewares = huma.Middlewares{sameOrigin, h.HumaUserMiddleware}
	huma.Register(api, op, browserSignout)
	op.Method, op.Path, op.OperationID = http.MethodPost, userPath+"/browser-password", "user-browser-change-password"
	huma.Register(api, op, browserChangePassword)
}

type cookieTransportKey struct{}
type cookiePresentKey struct{}

func requestIsSecure(r *http.Request) bool {
	if r == nil {
		return false
	}
	if r.TLS != nil {
		return true
	}
	if strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https") {
		return true
	}
	return h.SameOrigin(r) && strings.EqualFold(r.Header.Get("Origin"), "https://"+r.Host)
}

func contextWithCookieTransport(ctx huma.Context, r *http.Request) huma.Context {
	ctx = huma.WithValue(ctx, cookieTransportKey{}, requestIsSecure(r))
	if r != nil {
		if c, err := r.Cookie("Authorization"); err == nil && strings.TrimSpace(c.Value) != "" {
			ctx = huma.WithValue(ctx, cookiePresentKey{}, true)
		}
	}
	return ctx
}

func withCookieMeta(ctx huma.Context, next func(huma.Context)) {
	r := humagin.Unwrap(ctx).Request
	next(contextWithCookieTransport(ctx, r))
}

type bootstrapInput struct {
	Body struct {
		Username string `json:"username" minLength:"2" maxLength:"50" doc:"用户名"`
		Password string `json:"password" minLength:"3" maxLength:"100" doc:"密码"`
		Nickname string `json:"nickname,omitempty" maxLength:"50" doc:"昵称"`
	}
}

func browserBootstrap(ctx context.Context, input *bootstrapInput) (*browserSessionOutput, error) {
	created, err := userService.UserBootstrap(input.Body.Username, input.Body.Password, input.Body.Nickname)
	if err != nil {
		if errors.Is(err, userService.ErrAlreadyInitialized) {
			return nil, huma.NewError(http.StatusConflict, "系统已初始化，请直接登录")
		}
		return nil, mapError(err)
	}
	token, err := userService.AccessTokenGenerate(created.ID)
	if err != nil {
		return nil, humanaError(http.StatusInternalServerError, "生成 token 失败")
	}
	audit.LogSuccess(created.ID, created.Username, audit.ActionAdminUserCreate, "user", created.ID, h.GetClientIP(ctx), h.GetUserAgent(ctx), map[string]string{"bootstrap": "true"})
	return browserSessionResponse(ctx, token, "初始化成功"), nil
}

type browserSessionOutput struct {
	SetCookie    string `header:"Set-Cookie"`
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Message string `json:"message"`
	}
}

func browserSessionResponse(ctx context.Context, token, message string) *browserSessionOutput {
	secure, _ := ctx.Value(cookieTransportKey{}).(bool)
	c := http.Cookie{Name: "Authorization", Value: token, Path: "/", HttpOnly: true, Secure: secure, SameSite: http.SameSiteLaxMode} //nolint:gosec // HttpOnly, Secure and SameSite are all set
	if token == "" {
		c.MaxAge = -1
	} else {
		// The lifetime of the token, not of the browser session: a cookie without one is dropped on
		// close, and the user appears signed out while the server still accepts the token.
		c.MaxAge = int(userService.AccessTokenTTL / time.Second)
		c.Expires = time.Now().Add(userService.AccessTokenTTL)
	}
	out := &browserSessionOutput{SetCookie: c.String(), CacheControl: "no-store"}
	out.Body.Message = message
	return out
}

func browserSignin(ctx context.Context, input *signinInput) (*browserSessionOutput, error) {
	out, err := userSigninHandler(ctx, input)
	if err != nil {
		return nil, err
	}
	return browserSessionResponse(ctx, out.Body.Token, out.Body.Message), nil
}

func browserSignout(ctx context.Context, input *struct{}) (*browserSessionOutput, error) {
	if _, err := userSignoutHandler(ctx, input); err != nil {
		return nil, err
	}
	return browserSessionResponse(ctx, "", "已登出"), nil
}

func browserChangePassword(ctx context.Context, input *changePasswordInput) (*browserSessionOutput, error) {
	out, err := userChangePasswordHandler(ctx, input)
	if err != nil {
		return nil, err
	}
	return browserSessionResponse(ctx, out.Body.Token, out.Body.Message), nil
}
