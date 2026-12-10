package h

import (
	"context"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humagin"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"auth/model"
	userService "auth/service/user"
)

const (
	ctxUserKey  = "user"
	ctxTokenKey = "token"
)

type clientMetaKey struct{}

type clientMeta struct {
	ip             string
	userAgent      string
	forwardedProto string
}

func ClientMetaMiddleware(trustedProxies []string) func(huma.Context, func(huma.Context)) {
	prefixes := make([]netip.Prefix, 0, len(trustedProxies))
	for _, proxy := range trustedProxies {
		if prefix, err := netip.ParsePrefix(proxy); err == nil {
			prefixes = append(prefixes, prefix)
		} else if addr, err := netip.ParseAddr(proxy); err == nil {
			addr = addr.Unmap()
			prefixes = append(prefixes, netip.PrefixFrom(addr, addr.BitLen()))
		}
	}

	return func(ctx huma.Context, next func(huma.Context)) {
		gc := humagin.Unwrap(ctx)
		peerIP, ok := parseAddr(gc.RemoteIP())
		ip := ""
		proto := ""
		if gc.Request != nil && gc.Request.TLS != nil {
			proto = "https"
		}
		if ok {
			peerIP = peerIP.Unmap()
			ip = peerIP.String()
			for _, prefix := range prefixes {
				if prefix.Contains(peerIP) {
					ip = forwardedClientIP(ctx, ip)
					if fp := strings.TrimSpace(ctx.Header("X-Forwarded-Proto")); fp != "" {
						proto, _, _ = strings.Cut(fp, ",")
						proto = strings.TrimSpace(proto)
					}
					break
				}
			}
		}
		next(huma.WithValue(ctx, clientMetaKey{}, clientMeta{ip: ip, userAgent: ctx.Header("User-Agent"), forwardedProto: proto}))
	}
}

func forwardedClientIP(ctx huma.Context, peerIP string) string {
	for _, header := range [...]string{"CF-Connecting-IP", "True-Client-IP", "X-Real-IP", "X-Forwarded-For"} {
		value := ctx.Header(header)
		if header == "X-Forwarded-For" {
			value, _, _ = strings.Cut(value, ",")
		}
		if value = strings.TrimSpace(value); value != "" {
			return value
		}
	}
	return peerIP
}

func GetClientIP(ctx context.Context) string {
	meta, _ := ctx.Value(clientMetaKey{}).(clientMeta)
	return meta.ip
}

func GetUserAgent(ctx context.Context) string {
	meta, _ := ctx.Value(clientMetaKey{}).(clientMeta)
	return meta.userAgent
}

func GetForwardedProto(ctx context.Context) string {
	meta, _ := ctx.Value(clientMetaKey{}).(clientMeta)
	return meta.forwardedProto
}

// extractToken 从 Gin Context 提取认证 Token 并返回是否来自 Cookie。
// 优先级: 1. 非 Basic 的 Authorization Header 2. Authorization Cookie。
// 当请求头携带 X-Auth-Token-Encoding: base64 时，将 Authorization 按 UTF-8 Base64 解码，
// 以兼容包含中文/全角符号等非 ISO-8859-1 字符的管理员 Token。
func extractToken(c *gin.Context) (token string, fromCookie bool) {
	auth := c.GetHeader("Authorization")
	if auth != "" {
		trimmed := strings.TrimSpace(auth)
		// Basic auth is never a PineCode user session token; fall through to
		// Cookie so legacy Basic headers never clobber an active browser login.
		if !strings.HasPrefix(strings.ToLower(trimmed), "basic ") {
			token = trimmed
			if after, ok := strings.CutPrefix(trimmed, "Bearer "); ok {
				token = strings.TrimSpace(after)
			}
			if strings.EqualFold(strings.TrimSpace(c.GetHeader("X-Auth-Token-Encoding")), "base64") {
				decoded, err := base64.StdEncoding.DecodeString(token)
				if err != nil {
					return "", false
				}
				return string(decoded), false
			}
			return token, false
		}
	}

	if cookie, err := c.Cookie("Authorization"); err == nil && cookie != "" {
		return cookie, true
	}

	return "", false
}

func getToken(c *gin.Context) string {
	token, _ := extractToken(c)
	return token
}

// HumaUserMiddleware Huma 版本的认证中间件。
func HumaUserMiddleware(ctx huma.Context, next func(huma.Context)) {
	if !protectCookieWrite(ctx) {
		return
	}
	authenticateUser(ctx, getToken(humagin.Unwrap(ctx)), next)
}

func authenticateUser(ctx huma.Context, token string, next func(huma.Context)) {
	if token == "" {
		ctx.SetStatus(http.StatusUnauthorized)
		ctx.SetHeader("Content-Type", "application/json")
		_, _ = ctx.BodyWriter().Write([]byte(`{"_tag":"UnauthorizedError","code":"MISSING_TOKEN","message":"缺少认证凭证"}`))
		return
	}

	u, err := userService.AccessTokenVerify(token)
	if err != nil {
		switch {
		case errors.Is(err, userService.ErrTokenExpired):
			ctx.SetStatus(http.StatusUnauthorized)
			ctx.SetHeader("Content-Type", "application/json")
			_, _ = ctx.BodyWriter().Write([]byte(`{"_tag":"UnauthorizedError","code":"TOKEN_EXPIRED","message":"认证凭证已过期，请重新登录"}`))
		case errors.Is(err, userService.ErrAccountDisabled):
			ctx.SetStatus(http.StatusForbidden)
			ctx.SetHeader("Content-Type", "application/json")
			_, _ = ctx.BodyWriter().Write([]byte(`{"code":"ACCOUNT_DISABLED","message":"账号已被禁用"}`))
		default:
			ctx.SetStatus(http.StatusUnauthorized)
			ctx.SetHeader("Content-Type", "application/json")
			_, _ = ctx.BodyWriter().Write([]byte(`{"_tag":"UnauthorizedError","code":"INVALID_TOKEN","message":"认证凭证无效，请重新登录"}`))
		}
		return
	}

	ctx = huma.WithValue(ctx, ctxUserKey, u)
	ctx = huma.WithValue(ctx, ctxTokenKey, token)
	next(ctx)
}

// GetUserInfo 从 Huma Context 获取用户信息。
func GetUserInfo(ctx context.Context) *model.UserModel {
	userInfo, _ := ctx.Value(ctxUserKey).(*model.UserModel)
	return userInfo
}

// GetToken 从 Huma Context 获取当前已验证的原始 Token。
func GetToken(ctx context.Context) string {
	token, _ := ctx.Value(ctxTokenKey).(string)
	return token
}

// NewHumaLoggerMiddleware 创建 Huma 请求日志中间件。
func NewHumaLoggerMiddleware(logger *zap.Logger) func(ctx huma.Context, next func(huma.Context)) {
	if logger == nil {
		logger = zap.NewNop()
	}

	return func(ctx huma.Context, next func(huma.Context)) {
		start := time.Now()
		next(ctx)
		cost := time.Since(start)

		url := ctx.URL()
		fields := []zap.Field{
			zap.String("method", ctx.Method()),
			zap.String("path", url.Path),
			zap.Int("status", ctx.Status()),
			zap.Duration("cost", cost),
		}

		if op := ctx.Operation(); op != nil && op.OperationID != "" {
			fields = append(fields, zap.String("operationId", op.OperationID))
		}

		switch {
		case ctx.Status() >= 500:
			logger.Error("http request", fields...)
		case ctx.Status() >= 400:
			logger.Warn("http request", fields...)
		default:
			logger.Info("http request", fields...)
		}
	}
}

func matchAdminToken(adminTokens []string, token string) bool {
	matched := 0
	for _, adminToken := range adminTokens {
		if adminToken != "" {
			matched |= subtle.ConstantTimeCompare([]byte(adminToken), []byte(token))
		}
	}
	return matched == 1
}

// AdminTokenMiddleware 管理员 Token 验证中间件。
func AdminTokenMiddleware(adminTokens []string) func(huma.Context, func(huma.Context)) {
	return func(ctx huma.Context, next func(huma.Context)) {
		if !protectCookieWrite(ctx) {
			return
		}
		ginCtx := humagin.Unwrap(ctx)
		token := getToken(ginCtx)

		if token == "" {
			ctx.SetStatus(http.StatusUnauthorized)
			ctx.SetHeader("Content-Type", "application/json")
			_, _ = ctx.BodyWriter().Write([]byte(`{"code":"MISSING_TOKEN","message":"无权限"}`))
			return
		}

		if matchAdminToken(adminTokens, token) {
			next(ctx)
			return
		}

		ctx.SetStatus(http.StatusUnauthorized)
		ctx.SetHeader("Content-Type", "application/json")
		_, _ = ctx.BodyWriter().Write([]byte(`{"code":"UNAUTHORIZED","message":"无权限"}`))
	}
}

// AdminOrUserTokenMiddleware 允许任意已登录用户或有效的静态管理员 Token 访问。
// 遵循“登录即开放全部能力、未登录一律拒绝”的统一门禁规则。
func AdminOrUserTokenMiddleware(adminTokens []string) func(huma.Context, func(huma.Context)) {
	return func(ctx huma.Context, next func(huma.Context)) {
		if !protectCookieWrite(ctx) {
			return
		}
		ginCtx := humagin.Unwrap(ctx)
		token := getToken(ginCtx)

		if token == "" {
			ctx.SetStatus(http.StatusUnauthorized)
			ctx.SetHeader("Content-Type", "application/json")
			_, _ = ctx.BodyWriter().Write([]byte(`{"_tag":"UnauthorizedError","code":"MISSING_TOKEN","message":"缺少认证凭证"}`))
			return
		}

		if matchAdminToken(adminTokens, token) {
			next(ctx)
			return
		}

		u, err := userService.AccessTokenVerify(token)
		if err == nil {
			ctx = huma.WithValue(ctx, ctxUserKey, u)
			ctx = huma.WithValue(ctx, ctxTokenKey, token)
			next(ctx)
			return
		}

		if errors.Is(err, userService.ErrAccountDisabled) {
			ctx.SetStatus(http.StatusForbidden)
			ctx.SetHeader("Content-Type", "application/json")
			_, _ = ctx.BodyWriter().Write([]byte(`{"code":"ACCOUNT_DISABLED","message":"账号已被禁用"}`))
			return
		}

		ctx.SetStatus(http.StatusUnauthorized)
		ctx.SetHeader("Content-Type", "application/json")
		_, _ = ctx.BodyWriter().Write([]byte(`{"_tag":"UnauthorizedError","code":"UNAUTHORIZED","message":"认证凭证无效，请重新登录"}`))
	}
}

// ProtectOpenAPIDocs 在开启鉴权时保护 OpenAPI 文档与 Schema 路由。
func ProtectOpenAPIDocs(router *gin.Engine, docsPath string, adminTokens []string, noAuth bool) {
	if noAuth {
		return
	}
	docs := strings.TrimSpace(docsPath)
	if docs == "" {
		docs = "/docs"
	}
	isDocPath := func(p string) bool {
		if p == docs || strings.HasPrefix(p, docs+"/") {
			return true
		}
		if strings.HasPrefix(p, "/openapi") || strings.HasPrefix(p, "/schemas/") || p == "/schemas" {
			return true
		}
		return false
	}
	router.Use(func(c *gin.Context) {
		if !isDocPath(c.Request.URL.Path) {
			c.Next()
			return
		}
		token := getToken(c)
		if token != "" {
			if matchAdminToken(adminTokens, token) {
				c.Next()
				return
			}
			if _, err := userService.AccessTokenVerify(token); err == nil {
				c.Next()
				return
			}
		}
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
			"_tag":    "UnauthorizedError",
			"code":    "UNAUTHORIZED",
			"message": "请先登录后访问 API 文档",
		})
	})
}

// ProtectPprof guards /debug/pprof/* endpoints on the main HTTP server.
// In no-auth mode only same-origin loopback requests are allowed; otherwise an
// admin token or an authenticated admin user session is required.
func ProtectPprof(adminTokens []string, noAuth bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		if noAuth {
			if noAuthRequestAllowed(c.Request) {
				c.Next()
				return
			}
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{
				"code":    "INVALID_ORIGIN",
				"message": "无鉴权模式仅允许本机回环同源访问 pprof",
			})
			return
		}
		token := getToken(c)
		if token != "" {
			if matchAdminToken(adminTokens, token) {
				c.Next()
				return
			}
			if u, err := userService.AccessTokenVerify(token); err == nil {
				if u != nil && u.IsAdmin {
					c.Next()
					return
				}
				c.AbortWithStatusJSON(http.StatusForbidden, gin.H{
					"code":    "FORBIDDEN",
					"message": "仅管理员可访问 pprof 性能诊断端点",
				})
				return
			}
		}
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
			"_tag":    "UnauthorizedError",
			"code":    "UNAUTHORIZED",
			"message": "需要管理员凭证才能访问 pprof 性能诊断端点",
		})
	}
}

// parseAddr 解析对端地址，解析失败时返回零值，调用方据此跳过可信代理判断。
func parseAddr(raw string) (netip.Addr, bool) {
	parsed, err := netip.ParseAddr(raw)
	if err != nil {
		return netip.Addr{}, false
	}
	return parsed, true
}
