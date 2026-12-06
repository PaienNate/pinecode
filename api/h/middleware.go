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
	ip        string
	userAgent string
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
		peerIP, ok := parseAddr(humagin.Unwrap(ctx).RemoteIP())
		ip := ""
		if ok {
			peerIP = peerIP.Unmap()
			ip = peerIP.String()
			for _, prefix := range prefixes {
				if prefix.Contains(peerIP) {
					ip = forwardedClientIP(ctx, ip)
					break
				}
			}
		}
		next(huma.WithValue(ctx, clientMetaKey{}, clientMeta{ip: ip, userAgent: ctx.Header("User-Agent")}))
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

// getToken 从 Gin Context 获取 Token。
// 优先级: 1. Authorization Header 2. Authorization Cookie。
// 当请求头携带 X-Auth-Token-Encoding: base64 时，将 Authorization 按 UTF-8 Base64 解码，
// 以兼容包含中文/全角符号等非 ISO-8859-1 字符的管理员 Token。
func getToken(c *gin.Context) string {
	auth := c.GetHeader("Authorization")
	if auth != "" {
		token := strings.TrimSpace(auth)
		if after, ok := strings.CutPrefix(auth, "Bearer "); ok {
			token = strings.TrimSpace(after)
		}
		if strings.EqualFold(strings.TrimSpace(c.GetHeader("X-Auth-Token-Encoding")), "base64") {
			decoded, err := base64.StdEncoding.DecodeString(token)
			if err != nil {
				return ""
			}
			return string(decoded)
		}
		return token
	}

	if cookie, err := c.Cookie("Authorization"); err == nil && cookie != "" {
		return cookie
	}

	return ""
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
		_, _ = ctx.BodyWriter().Write([]byte(`{"code":"MISSING_TOKEN","message":"缺少认证凭证"}`))
		return
	}

	u, err := userService.AccessTokenVerify(token)
	if err != nil {
		switch {
		case errors.Is(err, userService.ErrTokenExpired):
			ctx.SetStatus(http.StatusUnauthorized)
			ctx.SetHeader("Content-Type", "application/json")
			_, _ = ctx.BodyWriter().Write([]byte(`{"code":"TOKEN_EXPIRED","message":"认证凭证已过期，请重新登录"}`))
		case errors.Is(err, userService.ErrAccountDisabled):
			ctx.SetStatus(http.StatusForbidden)
			ctx.SetHeader("Content-Type", "application/json")
			_, _ = ctx.BodyWriter().Write([]byte(`{"code":"ACCOUNT_DISABLED","message":"账号已被禁用"}`))
		default:
			ctx.SetStatus(http.StatusUnauthorized)
			ctx.SetHeader("Content-Type", "application/json")
			_, _ = ctx.BodyWriter().Write([]byte(`{"code":"INVALID_TOKEN","message":"认证凭证无效，请重新登录"}`))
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

// HumaRecoverMiddleware Huma 版本的 panic 恢复中间件。
func HumaRecoverMiddleware(ctx huma.Context, next func(huma.Context)) {
	defer func() {
		if r := recover(); r != nil {
			op := ctx.Operation()
			opID := ""
			if op != nil {
				opID = op.OperationID
			}
			if opID != "" {
				_ = opID
			}

			ctx.SetStatus(http.StatusInternalServerError)
			ctx.SetHeader("Content-Type", "application/json")
			_, _ = ctx.BodyWriter().Write([]byte(`{"code":"INTERNAL_ERROR","message":"服务器内部错误"}`))
		}
	}()
	next(ctx)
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

// AdminOrUserTokenMiddleware 管理员 Token 或管理员用户 Token 验证中间件。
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
			_, _ = ctx.BodyWriter().Write([]byte(`{"code":"MISSING_TOKEN","message":"无权限"}`))
			return
		}

		if matchAdminToken(adminTokens, token) {
			next(ctx)
			return
		}

		u, err := userService.AccessTokenVerify(token)
		if err == nil && u.IsAdmin {
			ctx = huma.WithValue(ctx, ctxUserKey, u)
			ctx = huma.WithValue(ctx, ctxTokenKey, token)
			next(ctx)
			return
		}

		ctx.SetStatus(http.StatusUnauthorized)
		ctx.SetHeader("Content-Type", "application/json")
		_, _ = ctx.BodyWriter().Write([]byte(`{"code":"UNAUTHORIZED","message":"无权限"}`))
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
