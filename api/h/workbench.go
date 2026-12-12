package h

import (
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"

	"auth/api/contract"
	userService "auth/service/user"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humagin"
	"github.com/gin-gonic/gin"
)

// AuthorizeWorkbenchGin enforces the same authentication and same-origin rules
// as ProtectWorkbench for non-Huma Gin endpoints (such as WebSocket upgrades).
func AuthorizeWorkbenchGin(c *gin.Context, noAuth bool) bool {
	if c == nil || c.Request == nil {
		return false
	}
	if c.Request.Header.Get("Origin") != "" && !SameOrigin(c.Request) {
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"message": "cross-origin request blocked"})
		return false
	}
	if noAuth {
		if !noAuthRequestAllowed(c.Request) {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"message": "--no-auth only allows local loopback browser requests"})
			return false
		}
		return true
	}
	token := getToken(c)
	if token == "" {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"_tag": "UnauthorizedError", "code": "MISSING_TOKEN", "message": "缺少认证凭证"})
		return false
	}
	if _, err := userService.AccessTokenVerify(token); err != nil {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"_tag": "UnauthorizedError", "code": "INVALID_TOKEN", "message": "认证凭证无效，请重新登录"})
		return false
	}
	return true
}

// ProtectWorkbench protects the Web contract, including its separately registered streams.
func ProtectWorkbench(api huma.API, noAuth bool) {
	api.UseMiddleware(func(ctx huma.Context, next func(huma.Context)) {
		op := ctx.Operation()
		if op == nil || !strings.HasPrefix(op.Path, "/api/") || strings.HasPrefix(op.Path, "/api/v1/") {
			next(ctx)
			return
		}
		// Sandboxed frames authenticate resource reads with their scoped, expiring ticket.
		if op.Path == "/api/canvas/frame/{token}/*path" && op.OperationID == "canvas.resource."+op.Method && (op.Method == http.MethodGet || op.Method == http.MethodHead) {
			next(ctx)
			return
		}
		// Local desktop OS actions (file manager reveal, external app launch, native
		// folder picker) interact with the host GUI, so restrict them to loopback
		// clients even when authenticated over LAN.
		switch op.OperationID {
		case "location.reveal", "location.openPath", "location.openEditor", "location.pickDirectory":
			if !isLoopbackPeer(humagin.Unwrap(ctx).Request) {
				ctx.SetStatus(http.StatusForbidden)
				ctx.SetHeader("Content-Type", "application/json")
				_, _ = ctx.BodyWriter().Write([]byte(`{"detail":"this operation is only available from loopback"}`))
				return
			}
		}
		if noAuth {
			if !noAuthRequestAllowed(humagin.Unwrap(ctx).Request) {
				rejectNoAuthRequest(ctx)
				return
			}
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

func isLoopbackPeer(r *http.Request) bool {
	if r == nil {
		return false
	}
	peerHost, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err != nil {
		peerHost = strings.TrimSpace(r.RemoteAddr)
	}
	peerIP, err := netip.ParseAddr(strings.Trim(peerHost, "[]"))
	return err == nil && peerIP.Unmap().IsLoopback()
}

func noAuthRequestAllowed(r *http.Request) bool {
	if !isLoopbackPeer(r) {
		return false
	}
	if !isLoopbackHostHeader(r.Host) {
		return false
	}
	if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		return false
	}
	if r.Header.Get("Origin") != "" && !SameOrigin(r) {
		return false
	}
	return true
}

func isLoopbackHostHeader(rawHost string) bool {
	host := strings.TrimSpace(rawHost)
	if host == "" {
		return false
	}
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	addr, err := netip.ParseAddr(host)
	return err == nil && addr.Unmap().IsLoopback()
}

func rejectNoAuthRequest(ctx huma.Context) {
	ctx.SetStatus(http.StatusForbidden)
	ctx.SetHeader("Content-Type", "application/json")
	_, _ = ctx.BodyWriter().Write([]byte(`{"code":"INVALID_ORIGIN","message":"无鉴权模式仅允许本机回环同源访问"}`))
}

func safeMethod(method string) bool {
	return method == http.MethodGet || method == http.MethodHead || method == http.MethodOptions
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
	c := humagin.Unwrap(ctx)
	if safeMethod(c.Request.Method) {
		return true
	}
	_, fromCookie := extractToken(c)
	if !fromCookie || SameOrigin(c.Request) {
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
