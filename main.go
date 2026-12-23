package main

import (
	"context"
	"fmt"
	"log"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/jessevdk/go-flags"

	"auth/api"
	"auth/internal/core/prewalk"
	"auth/internal/host/agentconfig"
	"auth/internal/host/platform"
	"auth/internal/host/servetray"
	"auth/internal/host/version"
	"auth/internal/llm"
	"auth/internal/migration/apidump"
	"auth/internal/migration/routegen"
	"auth/internal/workspace/lsp"
	"auth/internal/workspace/mcp"
	"auth/internal/workspace/tools/web"
	"auth/model"
	userService "auth/service/user"
	"auth/utils"
	"auth/utils/unilog"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	if len(os.Args) > 1 && os.Args[1] == "version" {
		fmt.Println(version.FormatCLI())
		return nil
	}
	if len(os.Args) > 1 && os.Args[1] == "user" {
		return runLocalAccount(os.Args[2:])
	}
	if len(os.Args) > 1 && os.Args[1] == "open" {
		return runTrayOpen(os.Args[2:])
	}
	if len(os.Args) > 1 && os.Args[1] == "import-coddy" {
		return runImportCoddy(os.Args[2:])
	}
	if len(os.Args) > 1 && os.Args[1] == "import-opencode" {
		return runImportOpenCode(os.Args[2:])
	}
	var opts struct {
		Version     bool   `short:"v" long:"version" description:"输出当前版本号、发布时间与构建信息后退出"`
		NoAuth      bool   `long:"no-auth" description:"仅在回环地址禁用工作台登录（本地测试）"`
		Multi       bool   `short:"m" long:"multi" description:"允许同时运行多个 PineCode 实例（跳过重复运行提示）"`
		HideUI      bool   `long:"hide-ui" description:"启动时不自动打开界面（常用于开机自启动）"`
		Install     bool   `short:"i" long:"install" description:"安装为系统服务"`
		Uninstall   bool   `long:"uninstall" description:"删除系统服务"`
		DumpOpenAPI bool   `long:"dump-openapi" description:"导出服务端实际服务的 OpenAPI 文档到 ui/openapi.huma.json 后退出"`
		GenAdapter  bool   `long:"gen-adapter" description:"从 ui/openapi.huma.json 生成 UI 路由表后退出"`
		Prewalk     bool   `long:"prewalk" description:"为启动会话武装 prewalk 交接"`
		NoPrewalk   bool   `long:"no-prewalk" description:"为启动会话禁用 prewalk 与 auto-prewalk（直到 /new）"`
		PrewalkInto string `long:"prewalk-into" description:"为启动会话武装 prewalk 并指定目标模型"`
		Pprof       string `long:"pprof" description:"启动仅本机回环的 pprof 诊断监听地址（例如 127.0.0.1:6060）"`
	}

	_, err := flags.Parse(&opts)
	if err != nil {
		if flags.WroteHelp(err) {
			return nil
		}
		return err
	}

	if opts.Version {
		fmt.Println(version.FormatCLI())
		return nil
	}

	prewalkStartup := prewalk.StartupOptions{
		Prewalk:     opts.Prewalk,
		NoPrewalk:   opts.NoPrewalk,
		PrewalkInto: opts.PrewalkInto,
	}
	if err := prewalkStartup.Validate(); err != nil {
		return err
	}

	if opts.Install {
		serviceInstall(true)
		return nil
	}

	if opts.Uninstall {
		serviceInstall(false)
		return nil
	}

	if opts.DumpOpenAPI {
		return apidump.Run(apidump.DefaultOut, apidump.DefaultDir)
	}

	if opts.GenAdapter {
		return routegen.Run(routegen.DefaultDoc, routegen.DefaultTypes, routegen.DefaultOut)
	}

	if err := servetray.CheckTempDir(); err != nil {
		return err
	}
	platform.HardenProcess()
	if !opts.Multi {
		if servetray.CheckAlreadyRunning() {
			return nil
		}
		appLock, lockErr := platform.AcquireAppLock("./data/app.lock")
		if lockErr != nil {
			return fmt.Errorf("实例锁获取失败（如确实需要多开请使用 --multi）: %w", lockErr)
		}
		defer appLock.Release()
	}
	servetray.SetHideUI(opts.HideUI)

	config, err := utils.ReadConfig()
	if err != nil {
		return fmt.Errorf("读取配置失败: %w", err)
	}
	if opts.Pprof != "" {
		config.PprofAddr = opts.Pprof
	}
	_, cleanupLog, err := unilog.Setup(&config.Log)
	if err != nil {
		return fmt.Errorf("初始化日志失败: %w", err)
	}
	defer cleanupLog()
	logInstancePaths(config)
	if config.RegisterOpen {
		log.Print("WARNING: public account registration is enabled by configuration")
	}

	if err := model.DBInit(config); err != nil {
		return fmt.Errorf("初始化数据库失败: %w", err)
	}
	defer model.DBClose()

	// MCP keeps the per-tool switches that are not repository content in the
	// database, and retained tool catalogs in the shared KV store. Wiring both is
	// what keeps the MCP package free of a database dependency.
	mcp.SetStore(model.NewMCPStore())
	if kv := model.GetKV(); kv != nil {
		mcp.SetCache(kv)
		web.SetCacheStore(kv)
		userService.SetSigninThrottleStore(kv)
		version.SetCacheStore(kv)
	}
	if migrated, err := model.MigrateMCPLegacyDisabled(agentconfig.Home()); err != nil {
		slog.Default().Warn("迁移旧 MCP 开关失败", "error", err)
	} else if migrated > 0 {
		slog.Default().Info("已将旧 MCP 开关写回声明文件", "count", migrated)
	}
	if imported, err := mcp.ImportExternal(agentconfig.Home(), ""); err != nil {
		slog.Default().Warn("导入外部 MCP 配置失败", "error", err)
	} else if imported > 0 {
		slog.Default().Info("已从本机外部配置导入 MCP（默认关闭）", "count", imported)
	}
	lsp.Shared().SetDisabled(config.Agent.LSP.Disabled)
	llm.SetACPLogger(slog.Default())
	defer llm.StopACPAgents()
	defer lsp.StopServers()
	defer mcp.CloseShared()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return api.Init(ctx, config, opts.NoAuth || config.NoAuth, prewalkStartup)
}
