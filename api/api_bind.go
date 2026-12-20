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
	"runtime"
	"runtime/debug"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"auth/api/captcha"
	"auth/api/compress"
	"auth/api/contract"
	"auth/api/contractimpl"
	"auth/api/h"
	"auth/api/user"
	"auth/internal/core/prewalk"
	"auth/internal/gateway"
	gatewayplatform "auth/internal/gateway/platform"
	"auth/internal/host/search"
	"auth/internal/host/sysmon"
	"auth/internal/host/version"
	"auth/internal/llm/models"
	"auth/internal/llm/statistics"
	"auth/internal/workspace/snapshot"
	"auth/internal/workspace/tools/web"
	"auth/internal/workspace/webfs"
	"auth/model"
	captchaService "auth/service/captcha"
	sessionService "auth/service/session"
	userService "auth/service/user"
	"auth/ui"
	"auth/utils"
)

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

	// 访问日志与 panic 恢复置于最外层：捕获包括压缩/解压在内的任意异常。
	router.Use(accessLogMiddleware())
	router.Use(gin.Recovery())

	// 先限制原始网络请求体大小，再经由 aurowora/compress 解压并二次限制解压后大小（防 zip bomb）。
	// SFTP 大文件流式上传接口在各自 handler 内单独应用 512 MiB 上限。
	isSFTPUpload := func(p string) bool {
		return strings.HasPrefix(p, "/api/ssh/hosts/") && strings.HasSuffix(p, "/sftp/upload")
	}
	router.Use(func(c *gin.Context) {
		limit := int64(bodyLimit)
		if isSFTPUpload(c.Request.URL.Path) {
			limit = maxSFTPUploadSize
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit)
		c.Next()
	})
	router.Use(compress.Middleware())
	router.Use(func(c *gin.Context) {
		limit := int64(bodyLimit)
		if isSFTPUpload(c.Request.URL.Path) {
			limit = maxSFTPUploadSize
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit)
		c.Next()
	})
	router.Use(func(c *gin.Context) {
		c.Header("X-Content-Type-Options", "nosniff")
		if isEmbeddedToolboxPath(c.Request.URL.Path) {
			c.Header("X-Frame-Options", "SAMEORIGIN")
		} else {
			c.Header("X-Frame-Options", "DENY")
		}
		c.Header("Referrer-Policy", "no-referrer")
		c.Next()
	})
	router.Use(corsMiddleware(config.CorsAllowOrigins, allowCredentials))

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

	// 初始化 Huma API（先挂 OpenAPI 文档鉴权保护，避免在开启 openapiEnabled 时未登录暴露文档）
	if config.OpenAPIEnabled {
		h.ProtectOpenAPIDocs(router, config.DocsPath, config.AdminTokens, noAuth)
	}
	h.HumaValidatePatch()
	api := h.NewAPI(router, config)

	// 注册验证码路由
	captcha.Register(api)

	// 注册用户与管理员路由
	user.Register(api, config)
	user.RegisterAdmin(api, config)

	sup := newRootSupervisor()
	supCtx, supCancel := context.WithCancel(ctx)
	supDone := sup.ServeBackground(supCtx)
	defer func() {
		supCancel()
		if err := <-supDone; err != nil && !errors.Is(err, context.Canceled) {
			slog.Default().WarnContext(ctx, "root supervisor exited with error", "error", err)
		}
	}()

	// 注册与前端契约（ui/openapi.huma.json）对齐的 /api/* 路由。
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
	msgCache := contractimpl.NewMessagePageCache(64)
	sup.Add(funcService("search-indexer", searchMgr.Serve))
	sessionService.SetOnAppendHook(func(sessionID string) {
		msgCache.InvalidateSession(sessionID)
		searchMgr.NotifyEntryAppended()
	})

	dbPath := strings.TrimSpace(config.DSN)
	if dbPath == "" || strings.Contains(dbPath, "://") {
		dbPath = "./data/auth.db"
	}
	logDir := strings.TrimSpace(config.Log.Director)
	if logDir == "" {
		logDir = "./data/logs"
	}
	sysMon := sysmon.New(sysmon.Config{
		StartedAt: time.Now(),
		DataDir:   "./data",
		DBPath:    dbPath,
		LogDir:    logDir,
	})
	sup.Add(funcService("sysmon-sampler", sysMon.Run))

	snapStore, snapErr := snapshot.NewStore("./data/snapshots")
	if snapErr != nil {
		log.Printf("snapshot store init warning: %v", snapErr)
	} else {
		defer snapStore.Close()
	}

	deps := contractimpl.PrepareDeps(contractimpl.Deps{
		Lifetime:       ctx,
		Statistics:     statistics.New("./data"),
		WebSearch:      web.NewSearchStore("./data/websearch.json"),
		Search:         searchMgr,
		Sysmon:         sysMon,
		Snapshots:      snapStore,
		Directory:      workingDir,
		PrewalkStartup: startup,
		MsgCache:       msgCache,
		Supervisor:     sup,
		// The build's own version, not the OpenAPI document version (config.APIVersion).
		Version: version.Short(),
	})
	sup.Add(oneShotService("acp-legacy-diff-compactor", deps.CompactLegacyACPDiffs))
	if kv := model.GetKV(); kv != nil {
		deps.Balances.SetCacheStore(kv)
	}
	if snapStore != nil {
		sup.Add(periodicService("snapshot-blob-gc", 24*time.Hour, func(context.Context) error {
			deps.SweepSnapshotBlobs()
			return nil
		}))
	}
	if deps.Jobs != nil {
		sup.Add(funcService("jobs-manager", deps.Jobs.Serve))
	}
	if deps.Terminals != nil {
		sup.Add(funcService("terminal-manager", deps.Terminals.Serve))
		termWS := newTerminalWSServer(deps.Terminals)
		sup.Add(funcService("terminal-ws", termWS.Serve))
		router.GET("/api/terminal/ws/:id", termWS.ginHandler(noAuth))
	}
	if deps.Egress != nil {
		sup.Add(funcService("egress-proxy", deps.Egress.Serve))
	}
	if deps.ShellSnapshots != nil {
		sup.Add(funcService("shell-snapshots-cleanup", func(ctx context.Context) error {
			<-ctx.Done()
			deps.ShellSnapshots.Close()
			return nil
		}))
	}
	if deps.MemoryMCP != nil {
		if err := deps.MemoryMCP.Start(); err != nil {
			slog.Default().WarnContext(ctx, "内置记忆 MCP 回环服务启动失败", "error", err)
		} else {
			sup.Add(funcService("memory-mcp", deps.MemoryMCP.Serve))
		}
	}
	if deps.SSH != nil {
		sup.Add(funcService("ssh-manager", deps.SSH.Serve))
		sshWS := newSSHWSServer(deps.SSH)
		sup.Add(funcService("ssh-ws", sshWS.Serve))
		router.GET("/api/ssh/shell/ws/:id", sshWS.ginHandler(noAuth))
		router.GET("/api/ssh/hosts/:id/sftp/download", sshSFTPDownloadHandler(deps.SSH, noAuth))
		router.POST("/api/ssh/hosts/:id/sftp/upload", sshSFTPUploadHandler(deps.SSH, noAuth))
	}
	if deps.SSHMCP != nil {
		if err := deps.SSHMCP.Start(); err != nil {
			slog.Default().WarnContext(ctx, "内置 SSH MCP 回环服务启动失败", "error", err)
		} else {
			sup.Add(funcService("ssh-mcp", deps.SSHMCP.Serve))
		}
	}
	if deps.Redis != nil {
		redisMgr := deps.Redis
		sup.Add(funcService("redis-manager-cleanup", func(c context.Context) error {
			<-c.Done()
			_ = redisMgr.Close()
			return nil
		}))
		router.GET("/redisui", func(c *gin.Context) {
			if !h.AuthorizeWorkbenchGin(c, noAuth) {
				return
			}
			if !utils.Current().Agent.Toolbox.RedisEnabled() {
				c.JSON(http.StatusNotFound, gin.H{"error": "Redis 客户端功能未启用"})
				return
			}
			c.Redirect(http.StatusFound, "/redisui/")
		})
		router.Any("/redisui/*path", func(c *gin.Context) {
			if !h.AuthorizeWorkbenchGin(c, noAuth) {
				return
			}
			if !utils.Current().Agent.Toolbox.RedisEnabled() {
				c.JSON(http.StatusNotFound, gin.H{"error": "Redis 客户端功能未启用"})
				return
			}
			redisMgr.ServeHTTP(c.Writer, c.Request)
		})
	}
	if deps.RedisMCP != nil {
		if err := deps.RedisMCP.Start(); err != nil {
			slog.Default().WarnContext(ctx, "内置 Redis MCP 回环服务启动失败", "error", err)
		} else {
			sup.Add(funcService("redis-mcp", deps.RedisMCP.Serve))
		}
	}
	if deps.MQTT != nil {
		mqttMgr := deps.MQTT
		sup.Add(funcService("mqtt-manager-cleanup", func(c context.Context) error {
			<-c.Done()
			_ = mqttMgr.Close()
			return nil
		}))
		router.GET("/mqttui", func(c *gin.Context) {
			if !h.AuthorizeWorkbenchGin(c, noAuth) {
				return
			}
			if !utils.Current().Agent.Toolbox.MQTTEnabled() {
				c.JSON(http.StatusNotFound, gin.H{"error": "MQTT 客户端功能未启用"})
				return
			}
			c.Redirect(http.StatusFound, "/mqttui/")
		})
		router.Any("/mqttui/*path", func(c *gin.Context) {
			if !h.AuthorizeWorkbenchGin(c, noAuth) {
				return
			}
			if !utils.Current().Agent.Toolbox.MQTTEnabled() {
				c.JSON(http.StatusNotFound, gin.H{"error": "MQTT 客户端功能未启用"})
				return
			}
			mqttMgr.ServeHTTP(c.Writer, c.Request)
		})
	}
	if deps.MQTTMCP != nil {
		if err := deps.MQTTMCP.Start(); err != nil {
			slog.Default().WarnContext(ctx, "内置 MQTT MCP 回环服务启动失败", "error", err)
		} else {
			sup.Add(funcService("mqtt-mcp", deps.MQTTMCP.Serve))
		}
	}

	gwRegistry := gateway.NewRegistry()
	gatewayplatform.RegisterAll(gwRegistry)
	gwMgr := gateway.NewManager(gwRegistry, model.NewGatewayStore(nil, nil), contractimpl.NewGatewayBackend(deps), slog.Default())
	if kv := model.GetKV(); kv != nil {
		gwMgr.SetDedupStore(kv)
	}
	sup.Add(funcService("im-gateway", func(c context.Context) error {
		if err := gwMgr.Start(c); err != nil {
			slog.Default().WarnContext(c, "im gateway startup warning", "error", err)
			return err
		}
		<-c.Done()
		gwMgr.Stop()
		return c.Err()
	}))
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

	// UI 配置（公开）
	router.GET("/api/v1/ui/config", func(c *gin.Context) {
		title := strings.TrimSpace(config.UITitle)
		if title == "" {
			title = "PineCode"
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

	// 初始化模型目录与统一跑分缓存（离线降级到内嵌快照）并由根监督树托管后台常驻循环
	if err := models.ConfigureStore("./data/models-catalog.json"); err != nil {
		log.Printf("model catalog cache load failed (using embedded baseline): %v", err)
	}
	if err := models.ConfigureBenchmarksStore("./data/models-benchmarks.json"); err != nil {
		log.Printf("model benchmarks cache load failed (using embedded baseline): %v", err)
	}
	sup.Add(funcService("models-sync", func(c context.Context) error {
		return models.RunBackgroundSync(c, func() (bool, string) {
			cur := utils.Current().Agent.ModelCatalog
			return cur.AutoSyncEnabled(), cur.SourceURL
		}, func() {
			_ = models.SyncBenchmarks(c)
			contract.PublishTypedEvent("model.updated", map[string]any{})
		})
	}))
	sup.Add(periodicService("models-benchmarks-sync", 24*time.Hour, func(c context.Context) error {
		if !utils.Current().Agent.ModelCatalog.AutoSyncEnabled() {
			return nil
		}
		if err := models.SyncBenchmarks(c); err != nil {
			slog.Default().DebugContext(c, "模型能力跑分同步跳过", "error", err)
			return nil
		}
		contract.PublishTypedEvent("model.updated", map[string]any{})
		return nil
	}))
	sup.Add(periodicService("version-update-check", 24*time.Hour, func(c context.Context) error {
		st := version.DefaultChecker().Check(c, false)
		if st.Error != "" {
			slog.Default().DebugContext(c, "后台版本更新检查跳过", "error", st.Error)
		}
		return nil
	}))
	sup.Add(periodicService("token-cleanup", time.Hour, func(c context.Context) error {
		if err := userService.AccessTokenCleanupExpired(); err != nil {
			slog.Default().WarnContext(c, "清理过期令牌失败", "error", err)
		}
		return nil
	}))
	sup.Add(periodicService("captcha-cleanup", 5*time.Minute, func(c context.Context) error {
		if err := captchaService.GetManager().CleanupExpired(c); err != nil {
			slog.Default().WarnContext(c, "清理过期验证码失败", "error", err)
		}
		return nil
	}))
	if deps.Memory != nil {
		memMgr := deps.Memory
		if recovered, err := memMgr.RecoverInterruptedRuns(ctx); err != nil {
			slog.Default().WarnContext(ctx, "清理中断的 Dream 整理记录失败", "error", err)
		} else if recovered > 0 {
			slog.Default().InfoContext(ctx, "已回收上次未完成的 Dream 整理记录", "count", recovered)
		}
		sup.Add(periodicService("memory-dream", 5*time.Minute, func(c context.Context) error {
			if _, err := memMgr.RunDream(c, "auto", false); err != nil {
				slog.Default().WarnContext(c, "后台 Dream 记忆巩固失败", "error", err)
			}
			return nil
		}))
	}

	// Reclaim transient startup allocations (WASM SQLite compilation, Huma
	// schema registration, model catalog parsing) before entering the serve loop.
	runtime.GC()
	debug.FreeOSMemory()

	return serveHTTP(ctx, addr, router)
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
		if strings.HasPrefix(path, "/api/") || strings.HasPrefix(path, "/debug/") {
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

func isEmbeddedToolboxPath(p string) bool {
	return p == "/redisui" || strings.HasPrefix(p, "/redisui/") ||
		p == "/mqttui" || strings.HasPrefix(p, "/mqttui/")
}
