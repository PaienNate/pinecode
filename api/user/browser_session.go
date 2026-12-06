package user

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humagin"

	"auth/api/h"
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
	op.Method, op.OperationID = http.MethodDelete, "user-browser-signout"
	op.Middlewares = huma.Middlewares{sameOrigin, h.HumaUserMiddleware}
	huma.Register(api, op, browserSignout)
	op.Method, op.Path, op.OperationID = http.MethodPost, userPath+"/browser-password", "user-browser-change-password"
	huma.Register(api, op, browserChangePassword)
}

type cookieTransportKey struct{}

func contextWithCookieTransport(ctx huma.Context, r *http.Request) huma.Context {
	return huma.WithValue(ctx, cookieTransportKey{}, r.TLS != nil || (h.SameOrigin(r) && r.Header.Get("Origin") == "https://"+r.Host))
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
