package h

import (
	"net/http"
	"net/url"
	"strings"

	"auth/api/contract"
	userService "auth/service/user"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humagin"
)

// ProtectWorkbench protects the Web contract, including its separately registered streams.
func ProtectWorkbench(api huma.API, noAuth bool) {
	api.UseMiddleware(func(ctx huma.Context, next func(huma.Context)) {
		op := ctx.Operation()
		if op == nil || !strings.HasPrefix(op.Path, "/api/") || strings.HasPrefix(op.Path, "/api/v1/") || noAuth {
			next(ctx)
			return
		}
		// Sandboxed frames authenticate resource reads with their scoped, expiring ticket.
		if op.Path == "/api/canvas/frame/{token}/*path" && op.OperationID == "canvas.resource."+op.Method && (op.Method == http.MethodGet || op.Method == http.MethodHead) {
			next(ctx)
			return
		}
		HumaUserMiddleware(ctx, func(authenticated huma.Context) {
			if op.OperationID == "event.subscribe" {
				token, _ := authenticated.Context().Value(ctxTokenKey).(string)
				authenticated = huma.WithValue(authenticated, contract.StreamAuthorizationKey, func() bool {
					_, err := userService.AccessTokenVerify(token)
					return err == nil
				})
			}
			next(authenticated)
		})
	})
}

func safeMethod(method string) bool {
	return method == http.MethodGet || method == http.MethodHead || method == http.MethodOptions
}

func cookieWriteAllowed(r *http.Request) bool {
	if safeMethod(r.Method) {
		return true
	}
	if r.Header.Get("Authorization") != "" {
		return true
	}
	return SameOrigin(r)
}

func SameOrigin(r *http.Request) bool {
	if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		return false
	}
	origin, err := url.Parse(r.Header.Get("Origin"))
	if err != nil || origin.Host == "" || !strings.EqualFold(origin.Host, r.Host) {
		return false
	}
	return origin.Scheme == "https" || (origin.Scheme == "http" && r.TLS == nil)
}

func protectCookieWrite(ctx huma.Context) bool {
	r := humagin.Unwrap(ctx).Request
	if _, err := r.Cookie("Authorization"); err != nil || cookieWriteAllowed(r) {
		return true
	}
	rejectCookieOrigin(ctx)
	return false
}

func rejectCookieOrigin(ctx huma.Context) {
	ctx.SetStatus(http.StatusForbidden)
	ctx.SetHeader("Content-Type", "application/json")
	_, _ = ctx.BodyWriter().Write([]byte(`{"code":"INVALID_ORIGIN","message":"请求来源不受信任"}`))
}
