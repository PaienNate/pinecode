package api

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"log"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"auth/api/attachment"
	"auth/api/audit"
	"auth/api/captcha"
	"auth/api/compress"
	"auth/api/contract"
	"auth/api/contractimpl"
	"auth/api/email"
	"auth/api/h"
	"auth/api/oauth"
	oauthServerAPI "auth/api/oauth_server"
	"auth/api/user"
	"auth/internal/gateway"
	gatewayplatform "auth/internal/gateway/platform"
	"auth/internal/llm/models"
	"auth/internal/prewalk"
	"auth/internal/search"
	"auth/internal/statistics"
	"auth/internal/tools/web"
	"auth/internal/version"
	"auth/internal/webfs"
	"auth/model"
	captchaService "auth/service/captcha"
	emailService "auth/service/email"
	oauthService "auth/service/oauth"
	oauthServer "auth/service/oauth_server"
	sessionService "auth/service/session"
	userService "auth/service/user"
	"auth/ui"
	"auth/utils"
)

type publicConfigResponse struct {
	RegisterOpen   bool   `json:"registerOpen"`
	OpenAPIEnabled bool   `json:"openapiEnabled"`
	DocsPath       string `json:"docsPath"`
	APITitle       string `json:"apiTitle"`
	APIVersion     string `json:"apiVersion"`
	UITitle        string `json:"uiTitle"`
}

func Init(ctx context.Context, config *utils.AppConfig, noAuth bool, prewalkStartup ...prewalk.StartupOptions) error {
	var startup prewalk.StartupOptions
	if len(prewalkStartup) > 0 {
		startup = prewalkStartup[0]
	}
	if err := startup.Validate(); err != nil {
		return err
	}
	addr := config.ServeAt
	if noAuth {
		addr = noAuthListenAddress(addr)
		log.Printf("WARNING: workbench authentication is disabled (%s)", addr)
	}
	allowCredentials := config.CorsAllowOrigins != "*"

	bodyLimit := int(config.ImageSizeLimit * 1024)
	if bodyLimit < 32*1024*1024 {
		bodyLimit = 32 * 1024 * 1024
	}

	gin.SetMode(gin.ReleaseMode)
	router := gin.New()

	// 请求体上限：gin 没有内置限制，用 MaxBytesReader 包一层。
	router.Use(func(c *gin.Context) {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, int64(bodyLimit))
		c.Next()
	})
	// 压缩：请求体支持 gzip/zstd 解压，响应按 Accept-Encoding 协商（zstd 优先）。
	router.Use(compress.Request(), compress.Response())
	router.Use(func(c *gin.Context) {
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("X-Frame-Options", "DENY")
		c.Header("Referrer-Policy", "no-referrer")
		c.Next()
	})
	router.Use(corsMiddleware(config.CorsAllowOrigins, allowCredentials))
	// 输出到 stderr：容器/服务里更容易收集日志。
	router.Use(accessLogMiddleware())
	// recover 放在日志后面：panic 不会把日志直接打断（否则只看到 500，没有 trace）。
	router.Use(gin.Recovery())

	// OAuth Server 授权页：浏览器访问 /oauth/authorize 时跳转到内置页面
	// - 浏览器导航请求 Accept 通常包含 text/html
	// - JS fetch 默认 Accept 为 */*，会继续走 API JSON 逻辑
	router.Use(func(c *gin.Context) {
		if !strings.HasPrefix(c.Request.URL.Path, "/oauth/authorize") || c.Request.Method != http.MethodGet {
			c.Next()
			return
		}
		if !strings.Contains(c.GetHeader("Accept"), "text/html") {
			c.Next()
			return
		}
		target := "/oauth-authorize.html"
		if q := c.Request.URL.RawQuery; q != "" {
			target += "?" + q
		}
		c.Redirect(http.StatusFound, target)
		c.Abort()
	})

	// 初始化验证码服务
	captchaService.Init(&captchaService.Config{
		Enabled:         config.Captcha.Enabled,
		LoginEnabled:    config.Captcha.LoginEnabled,
		RegisterEnabled: config.Captcha.RegisterEnabled,
		Length:          config.Captcha.Length,
		Width:           config.Captcha.Width,
		Height:          config.Captcha.Height,
		ExpireSeconds:   config.Captcha.ExpireSeconds,
	})

	// 初始化 OAuth 服务
	oauthCfg := &oauthService.Config{RegisterOpen: config.RegisterOpen}
	if config.OAuth.GitHub != nil {
		oauthCfg.GitHub = &oauthService.ProviderConfig{
			Enabled:      config.OAuth.GitHub.Enabled,
			ClientID:     config.OAuth.GitHub.ClientID,
			ClientSecret: config.OAuth.GitHub.ClientSecret,
			RedirectURL:  config.OAuth.GitHub.RedirectURL,
		}
	}
	if config.OAuth.Google != nil {
		oauthCfg.Google = &oauthService.ProviderConfig{
			Enabled:      config.OAuth.Google.Enabled,
			ClientID:     config.OAuth.Google.ClientID,
			ClientSecret: config.OAuth.Google.ClientSecret,
			RedirectURL:  config.OAuth.Google.RedirectURL,
		}
	}
	oauthService.Init(oauthCfg)

	// 初始化邮箱服务
	if config.Email.Enabled {
		emailService.InitSMTPClient(&config.Email)
		emailService.InitVerifyCodeManager(
			config.Email.VerifyCodeTTL,
			config.Email.VerifyCodeResendInterval,
			config.Email.VerifyCodeDailyMax,
		)
	}

	// 初始化 Huma API（先挂 OpenAPI 文档鉴权保护，避免在开启 openapiEnabled 时未登录暴露文档）
	if config.OpenAPIEnabled {
		h.ProtectOpenAPIDocs(router, config.DocsPath, config.AdminTokens, noAuth)
	}
	h.HumaValidatePatch()
	api, _ := h.NewAPI(router, config)

	// 注册验证码路由
	captcha.Register(api)

	// 注册 OAuth 路由
	oauth.Register(api)
	oauth.RegisterAdmin(api, config)

	// 注册邮箱验证路由
	email.Register(api, config)

	// 注册用户相关路由 (Huma 方式)
	user.Register(api, config)

	// 注册管理员相关路由 (Huma 方式)
	user.RegisterAdmin(api, config)

	// 注册审计日志路由
	audit.Register(api, config)

	// 注册 OAuth Server 路由（作为 OAuth 提供者）
	oauthServerAPI.Register(api, config)
	oauthServerAPI.RegisterAdmin(api, config)
	oauthServerAPI.RegisterSelf(api, config)

	// 注册附件路由 (Huma 方式)
	attachment.Register(api, config)

	// 注册与前端契约（ui/openapi.json）对齐的 /api/* 路由。
	// 已实现的领域返回真实数据，未实现的由 contract 层返回其响应类型的零值，
	// 保证 UI 拿到的是形状正确的空数据而不是 404。
	workingDir, _ := os.Getwd()
	if root := strings.TrimSpace(config.WorkspaceRoot); root != "" {
		workingDir = root
	}
	searchMgr := search.NewManager("./data", func() (*gorm.DB, error) {
		rdb := model.GetReadDB()
		if rdb == nil {
			return nil, errors.New("database is not initialized")
		}
		return rdb, nil
	})
	searchMgr.Start(ctx)
	defer func() { _ = searchMgr.Close() }()
	sessionService.SetOnAppendHook(func(string) {
		searchMgr.NotifyEntryAppended()
	})

	deps := contractimpl.PrepareDeps(contractimpl.Deps{
		Lifetime:       ctx,
		Statistics:     statistics.New("./data"),
		WebSearch:      web.NewSearchStore("./data/websearch.json"),
		Search:         searchMgr,
		Directory:      workingDir,
		PrewalkStartup: startup,
		// The build's own version, not the OpenAPI document version (config.APIVersion).
		Version: version.Short(),
	})
	gwRegistry := gateway.NewRegistry()
	gatewayplatform.RegisterAll(gwRegistry)
	gwMgr := gateway.NewManager(gwRegistry, model.NewGatewayStore(nil, nil), contractimpl.NewGatewayBackend(deps), slog.Default())
	if err := gwMgr.Start(ctx); err != nil {
		log.Printf("im gateway startup warning: %v", err)
	}
	defer gwMgr.Stop()
	deps.Gateway = gwMgr

	// QQ 官方机器人 Webhook 回调入口：绕过工作台登录中间件，由 botgo 独立进行 Ed25519 签名校验与 OpCode 13 握手。
	router.POST("/api/gateway/webhook/qqbot/:channelID", func(c *gin.Context) {
		if err := gwMgr.HandleWebhook(c.Param("channelID"), c.Writer, c.Request); err != nil {
			if errors.Is(err, gateway.ErrChannelNotFound) {
				c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
				return
			}
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		}
	})

	h.ProtectWorkbench(api, noAuth)
	contract.RegisterAll(api, contractimpl.New(deps))

	// 配置接口
	router.GET("/api/v1/config", func(c *gin.Context) {
		docsPath := ""
		if config.OpenAPIEnabled {
			docsPath = config.DocsPath
		}
		c.JSON(http.StatusOK, publicConfigResponse{
			RegisterOpen:   config.RegisterOpen,
			OpenAPIEnabled: config.OpenAPIEnabled,
			DocsPath:       docsPath,
			APITitle:       config.APITitle,
			APIVersion:     config.APIVersion,
			UITitle:        config.UITitle,
		})
	})

	// UI 配置（公开）
	router.GET("/api/v1/ui/config", func(c *gin.Context) {
		title := strings.TrimSpace(config.UITitle)
		if title == "" {
			title = "Auth Service"
		}
		allowedRedirectHosts := config.AllowedRedirectHosts
		if allowedRedirectHosts == nil {
			allowedRedirectHosts = []string{}
		}
		needsBootstrap := false
		if !noAuth {
			if count, err := userService.UserCount(); err == nil && count == 0 {
				needsBootstrap = true
			}
		}
		c.JSON(http.StatusOK, gin.H{
			"title":                title,
			"allowedRedirectHosts": allowedRedirectHosts,
			"registerOpen":         config.RegisterOpen,
			"noAuth":               noAuth,
			"needsBootstrap":       needsBootstrap,
		})
	})

	// 性能诊断端点（/debug/pprof/*）：开启鉴权时仅允许管理员或 adminToken 访问，
	// --no-auth 模式仅允许本机回环同源访问。
	mountPprof(router, config.AdminTokens, noAuth)
	if pprofAddr := resolvePprofAddr(config.PprofAddr); pprofAddr != "" {
		if err := startPprofListener(ctx, pprofAddr); err != nil {
			return err
		}
	}

	// 静态文件服务 (前端页面)
	mountStatic(router, config)

	// 初始化模型目录缓存（离线降级到内嵌快照）并按配置启动后台 models.dev 异步同步
	if err := models.ConfigureStore("./data/models-catalog.json"); err != nil {
		log.Printf("model catalog cache load failed (using embedded baseline): %v", err)
	}
	models.StartBackgroundSync(ctx, func() (bool, string) {
		cur := utils.Current().Agent.ModelCatalog
		return cur.AutoSyncEnabled(), cur.SourceURL
	}, func() {
		contract.PublishTypedEvent("model.updated", map[string]any{})
	})

	go cleanupExpiredTokens(ctx)
	return serveHTTP(ctx, addr, router)
}

func cleanupExpiredTokens(ctx context.Context) {
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		if err := errors.Join(
			userService.AccessTokenCleanupExpired(),
			userService.PasswordResetTokenCleanupExpired(),
			oauthServer.CleanupExpiredCodes(),
			oauthServer.CleanupExpiredTokens(),
		); err != nil {
			log.Printf("清理过期令牌失败: %v", err)
		}
	}
}

// mountStatic 挂载静态文件
func mountStatic(router *gin.Engine, cfg *utils.AppConfig) {
	var fs http.FileSystem

	// 检查自定义 UI 目录
	if cfg.UIOverwrite != "" {
		if info, err := os.Stat(cfg.UIOverwrite); err != nil {
			fmt.Printf("警告: 自定义前端目录不存在，回退到内置资源: %s\n", cfg.UIOverwrite)
		} else if !info.IsDir() {
			fmt.Printf("警告: UIOverwrite 不是目录，回退到内置资源: %s\n", cfg.UIOverwrite)
		} else {
			fs = http.Dir(cfg.UIOverwrite)
			fmt.Printf("使用自定义前端目录: %s\n", cfg.UIOverwrite)
		}
	}

	// 使用内置资源
	if fs == nil {
		fs = http.FS(ui.Root)
	}

	fileServer := http.FileServer(fs)

	// 未命中路由时提供前端资源：存在的文件直接返回，其余回退到 index.html，
	// 让前端路由自己决定显示什么。
	router.NoRoute(func(c *gin.Context) {
		path := c.Request.URL.Path
		if strings.HasPrefix(path, "/api/") || strings.HasPrefix(path, "/oauth/") || strings.HasPrefix(path, "/coddy/") || strings.HasPrefix(path, "/debug/") {
			c.Status(http.StatusNotFound)
			return
		}
		// The entry document is served here rather than by FileServer: it carries
		// the build's version, and FileServer would redirect /index.html to ./ .
		if path == "/" || path == "/index.html" {
			if !serveIndex(c, fs) {
				c.Status(http.StatusNotFound)
			}
			return
		}
		if !webfs.HasDotSegment(path) {
			if entry, err := fs.Open(path); err == nil {
				info, statErr := entry.Stat()
				_ = entry.Close()
				if statErr == nil && !info.IsDir() {
					if ct, ok := webfs.ContentType(path); ok {
						c.Header("Content-Type", ct)
					}
					fileServer.ServeHTTP(c.Writer, c.Request)
					return
				}
			}
		}
		if !serveIndex(c, fs) {
			c.Status(http.StatusNotFound)
		}
	})
}

// versionMetaName is the meta tag through which the served UI learns the
// version of the binary that shipped it.
const versionMetaName = "pinecode-version"

// serveIndex answers with the SPA entry document plus the build version. It
// reports false when the filesystem has no usable index.html, so the caller
// keeps the plain 404 for an unbuilt UI.
func serveIndex(c *gin.Context, fs http.FileSystem) bool {
	index, err := fs.Open("/index.html")
	if err != nil {
		return false
	}
	defer index.Close()
	info, err := index.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	document, err := io.ReadAll(index)
	if err != nil {
		return false
	}
	document = injectVersionMeta(document, version.Short())
	c.Header("Cache-Control", "no-cache")
	http.ServeContent(c.Writer, c.Request, "index.html", info.ModTime(), bytes.NewReader(document))
	return true
}

// injectVersionMeta inserts the version meta ahead of </head>. A document
// without </head> is served unchanged rather than mangled.
func injectVersionMeta(document []byte, buildVersion string) []byte {
	end := bytes.Index(document, []byte("</head>"))
	if end < 0 {
		return document
	}
	meta := []byte(`<meta name="` + versionMetaName + `" content="` + html.EscapeString(buildVersion) + `">`)
	out := make([]byte, 0, len(document)+len(meta))
	out = append(out, document[:end]...)
	out = append(out, meta...)
	out = append(out, document[end:]...)
	return out
}
