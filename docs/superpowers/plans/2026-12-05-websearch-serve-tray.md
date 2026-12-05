# Web 搜索与 Windows Web 服务托盘实施计划

规格：`docs/superpowers/specs/2026-12-05-websearch-serve-tray-design.md`。Go 命令使用项目指定的 Go 1.25；前端命令用 `zsh -lic`（Node 24、pnpm 10）。每项先写验收用例，再移植，通过后写入 SDD ledger。

## Task 1 — 多引擎执行与逐引擎报告

- 边界：`internal/tools/web`。移植 coddy-agent 的 11 个适配器及必要的解析、去重和限流逻辑，保持既有 webfetch 不变；不移植针对封锁或挑战的规避逻辑。公共 API 优先，operator 配置的 SearXNG 不接受会话传入的 endpoint。
- 测试：每个适配器使用 fixture/假 HTTP 服务；表驱动测试覆盖 `ok/empty/blocked/error`、合并顺序和去重、全失败、网络/响应体上限、超时及限制并发；检测模式绕过缓存且独立统计引擎命中数。
- 验证：`go test ./internal/tools/web -count=1`。
- 依赖：无。

## Task 2 — 搜索配置、检测契约及会话工具

- 边界：`internal/agentconfig` / 现有配置持久化、`api/contract`、`api/contractimpl`、`internal/tooling` 和 `internal/tools`。接入配置读写与逐项或全量检测的授权边界；接入普通会话 loadout，与设置探测共用 Task 1 引擎和配置解析。Huma 生成 OpenAPI、heyapi 和路由 adapter，核对命名空间与响应解包路径。
- 测试：配置保存对下一次搜索生效；不同密钥更新状态不回显、不串用；未授权请求无网络副作用；检查只读且绕过缓存；同一假引擎从检测和会话工具得到一致结果；无效引擎和参数被拒绝。会话工具输出包含可解析的结果及单引擎诊断，不向模型泄露密钥。
- 验证：`go test ./internal/agentconfig ./internal/tools/... ./api/contract... -count=1`；`zsh -lic 'export PATH=/usr/local/go/bin:$PATH; cd ui && pnpm generate'`。
- 依赖：Task 1。

## Task 3 — Web 设置页与时间线呈现

- 边界：`ui/packages/app/src/settings`、中英文 i18n、必要时 `ui/packages/session-ui/src/tools`。接入服务器设置路线和搜索目录，用生成的 SDK 读写配置及触发实网检测；保留 dock 的 provider 表单职责。对服务器切换或页面卸载时的迟到响应做隔离。结果呈现可点击、可复制，提供逐引擎结果与脱敏错误。
- 测试：在浏览器的假 SDK/服务上下文验证单项和全量报告、保存、错误、密钥占位及服务器切换；用含真实 API 契约的会话工具结果验证链接和失败报告。优先扩充设置路由与工具 UI 现有测试；若 Bun 不可用，保留自动化用例并用浏览器验证实际路径。
- 验证：`zsh -lic 'cd ui && pnpm typecheck && pnpm build'`；项目支持时运行 `bun run test:unit`；运行 Vite 与 Go 服务，打开设置页并在会话验证。
- 依赖：Task 2。

## Task 4 — Windows 托盘及 Explorer 入口

- 边界：新建独立 serve tray 平台包，适配 `main.go`、`api/api_bind.go` 和会话服务。复用 coddy-agent `external/serveui` 的消息循环与托盘行为；接入 PineCode 真实 URL、最近项目、目录选择、正常关闭；移植当前用户 Explorer verbs 和认证的本机实例控制。避免依赖 Windows 专属代码构建其他平台，系统服务和无交互桌面不显示托盘。
- 测试：桌面无关用例覆盖正确的实例选择、会话 URL、最近路径去重及截断、目录取消或错误、控制请求认证、退出与托盘失败降级。Windows 侧验证路径转义和三类注册项；交互机实测图标、默认浏览器、目录、右键注册/撤销、浏览器关闭不终止及托盘退出有序。
- 验证：`go test ./...`；`GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -o /tmp/pinecode-tray.exe .`；需要 Windows 交互机作原生验收，不能用交叉构建代替。
- 依赖：无，可与搜索独立交付；不与 Task 2 的契约生成并发写共享文件。

## Task 5 — 文档与整体验收

- 边界：`TODO.md`、README 或部署说明。记录搜索配置、检测状态、实网额度和 Windows 启动/右键语义。压缩归已完成、Solid 暂不排修、撤下自建 `spawn_agent`，权限撤销仍独立保留。
- 验收：完整 Go 测试、Windows 交叉构建、前端生产构建、类型检查、`git diff --check`，使用新 Go 构建启动并验证 `/api/info`。目标部署实网测试逐引擎记录（凭据缺失不是通过），有 Windows 环境时完成原生清单；缺环境的项明确列为未验证。
- 依赖：Task 1–4。

## Review Focus

1. 检测 API 的部署授权是否独立有效，秘密是否可能从持久化、日志、错误体或重定向回显；自托管目的端是否只能由有权配置的操作者管理。
2. 模型与检测是否确实共用适配器，全部失败不能被吞成零结果；实网有额度或限流时不绕过。
3. Explorer 命令是否安全引用路径、只处理本机认证请求、选择正确实例；托盘退出与服务停止是否能互相唤醒，托盘未就绪是否会挂住正常服务。
4. SDK 的 `websearch` 操作映射、响应形状、跨服务器切换及 UI 链接协议是否正确；不把 `501` 的 provider 列表误作诊断入口。
5. Linux/headless、系统服务、安装卸载及 OpenAPI 生成入口保持行为；Windows 原生环境是单独验收。
