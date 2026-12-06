package api

import (
	"fmt"
	"net"
	"net/http"

	"auth/api/h"
	"os"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

func localTestRequestsOnly(c *gin.Context) {
	r := c.Request
	host := r.Host
	if name, _, err := net.SplitHostPort(host); err == nil {
		host = name
	}
	host = strings.Trim(host, "[]")
	site := r.Header.Get("Sec-Fetch-Site")
	if (!strings.EqualFold(host, "localhost") && !net.ParseIP(host).IsLoopback()) ||
		(site != "" && site != "same-origin" && site != "none") ||
		(r.Header.Get("Origin") != "" && !h.SameOrigin(r)) {
		c.AbortWithStatus(http.StatusForbidden)
		return
	}
	c.Next()
}

// corsMiddleware 按配置放行跨源请求。
//
// 允许来源为 * 且需要携带凭证时不能回 *（浏览器会拒绝），此时回显请求的 Origin。
// 预检响应必须带上允许的方法与请求头，否则浏览器会拦下带 Content-Type 的请求。
func corsMiddleware(allowOrigins string, allowCredentials bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		origin := c.GetHeader("Origin")

		allowed := ""
		switch {
		case allowOrigins == "":
			// 未配置时不放行任何跨源请求。
		case allowOrigins == "*" && allowCredentials:
			allowed = origin
		case allowOrigins == "*":
			allowed = "*"
		case origin != "" && originAllowed(origin, allowOrigins):
			allowed = origin
		}

		if allowed != "" {
			c.Header("Access-Control-Allow-Origin", allowed)
			if allowCredentials {
				c.Header("Access-Control-Allow-Credentials", "true")
			}
			c.Header("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
			c.Header("Access-Control-Allow-Headers", allowedHeaders(c))
			c.Header("Access-Control-Expose-Headers", "Content-Length")
			c.Header("Access-Control-Max-Age", "3600")
			// 响应随 Origin 变化，缓存必须按它分开。
			c.Writer.Header().Add("Vary", "Origin")
		}

		if c.Request.Method == http.MethodOptions {
			c.AbortWithStatus(http.StatusNoContent)
			return
		}
		c.Next()
	}
}

// allowedHeaders answers the preflight with the headers the browser asked about.
//
// The UI sends its own capability headers (x-opencode-capabilities and friends),
// and a fixed list turns every new one into a blocked request. Echoing the
// request's own list keeps the allow-list in step with the client, and the
// fixed defaults still cover a request that asks for nothing.
func allowedHeaders(c *gin.Context) string {
	const defaults = "Origin, Content-Type, Accept, Authorization, X-Auth-Token-Encoding, ChannelId, X-Requested-With"

	requested := strings.TrimSpace(c.GetHeader("Access-Control-Request-Headers"))
	if requested == "" {
		return defaults
	}
	return requested + ", " + defaults
}

// originAllowed reports whether origin appears in a comma separated allow list.
func originAllowed(origin, allowOrigins string) bool {
	for _, candidate := range strings.Split(allowOrigins, ",") {
		if strings.EqualFold(strings.TrimSpace(candidate), origin) {
			return true
		}
	}
	return false
}

// accessLogMiddleware 按原有格式输出访问日志。
//
// err 一列补全 Huma 的错误详情（否则 500 只能看到状态码），写在 gin 的上下文里。
func accessLogMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		c.Next()

		detail := "-"
		if value, ok := c.Get("huma_error"); ok {
			if text, ok := value.(string); ok && text != "" {
				detail = text
			}
		}

		fmt.Fprintf(os.Stderr, "%s | %d | %13v | %s | %s | %s | %s\n",
			start.Format("15:04:05"),
			c.Writer.Status(),
			time.Since(start),
			c.ClientIP(),
			c.Request.Method,
			accessLogPath(c.Request.URL.Path),
			detail,
		)
	}
}

func accessLogPath(path string) string {
	const prefix = "/api/canvas/frame/"
	if rest, ok := strings.CutPrefix(path, prefix); ok {
		_, resource, _ := strings.Cut(rest, "/")
		return prefix + "[redacted]/" + resource
	}
	return path
}
