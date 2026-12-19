# AGENTS.md

本文件面向在 PineCode 仓库中协作的开发者与 AI 代理，约定构建命令、目录结构、代码规范及常见排坑要点。

> 前端状态边界、Suspense、字体、滚动条与时间线性能等细则另见 [`ui/packages/app/AGENTS.md`](ui/packages/app/AGENTS.md)。

---

## 1. 项目定位

PineCode 是基于 **Go 后端 + SolidJS 前端** 的自托管 Web 编码代理（Web Coding Agent）：

- **只保留 Web 面**：桌面壳、TUI、浏览器插件、独立主题包均已移除，**不要重新引入**。
- **单二进制分发**：前端构建产物通过 `//go:embed all:dist` 打包进 Go 二进制；SQLite 驱动使用纯 Go 的 `ncruces/go-sqlite3`（`CGO_ENABLED=0` 可跨平台编译）。
- **契约单向驱动**：`api/contract/*.go` 是接口契约的唯一权威，OpenAPI 文档与前端 TypeScript 客户端均由其单向生成。
- **版本唯一来源（SemVer 2.0）**：以 Git Tag（`v*`）为唯一发版源，由 `internal/host/version` 使用 `github.com/Masterminds/semver/v3` 结合 `Makefile`/CI/`Dockerfile` 注入的 `buildVersion`（`git describe --tags --long --match "v*"`）与 `versioninfo/v2` 的 VCS 元数据生成带发布日期的 SemVer 字符串（正式版 `vX.Y.Z+YYYYMMDD`，开发版 `vX.Y.(Z+1)-dev.N+YYYYMMDD.<sha>`）；裸 `go run` 自动回退 `v0.0.0-dev+YYYYMMDD.<sha>`，不维护额外的手动版本号文件。

---

## 2. 环境要求

| 工具 | 要求版本 | 说明 |
| --- | --- | --- |
| Go | `1.25.x` | `go.mod` 声明 `module auth`、`go 1.25.0` |
| Node.js | `>= 24.14.0` | `rolldown` 依赖 Node 24 的 `node:util` `styleText`；Web 工作区不需要 Bun |
| pnpm | `10.27.0` | 前端 monorepo 包管理 |
| golangci-lint | `v2` | 对应根目录 `.golangci.toml`（`version = '2'`） |

> **Shell 陷阱**：部分开发机的非登录 `bash` 默认命中旧版 Node（如 v18），执行 pnpm/vite 会直接报错。如遇到 Node 版本不对，请通过登录 shell（如 `zsh -lic '...'`）运行前端命令，并先用 `node -v` 确认版本 `>= 24.14.0`。

---

## 3. 构建、测试与开发命令

### 3.1 完整构建与 Make 目标

根目录 [`Makefile`](Makefile) 拆分了前端构建、嵌入暂存与后端编译（可通过 `GO` / `ZSH` / `PNPM` / `BINARY` / `UI_DIST` / `UI_EMBED_DIR` 覆盖变量）：

```bash
make ui        # 构建前端到 ui/packages/app/dist
make embed     # 将前端产物同步到 ui/dist（移除 *.map，保留 .gitkeep）
make backend   # 仅编译 Go 二进制到 bin/pinecode（未构建前端时携带占位目录）
make build     # 串联执行 ui -> embed -> backend（默认目标）
make clean     # 清理构建产物，保留 ui/dist/.gitkeep 占位文件
```

按需裁剪内置 IM 网关平台（默认全部编入）：

```bash
go build -trimpath -tags "no_feishu,no_dingtalk,no_qqbot" -o bin/pinecode .
```

Docker 多阶段镜像构建（内含前端构建与单二进制打包）：

```bash
docker build -t pinecode .
```

### 3.2 本地开发启动

- **后端**（修改 Go 代码后必须重新编译并重启，默认监听 `:4007`）：

```bash
go run . --no-auth        # 本地开发快捷启动（仅回环禁用工作台登录）
# 或编译运行：
make backend && ./bin/pinecode
```

- **前端**（支持 HMR，修改前端代码无需重启；默认监听 `127.0.0.1:3000`，通过 Vite 代理将 `/api` 转发到 `PINECODE_BACKEND`，默认 `http://127.0.0.1:4007`）：

```bash
cd ui && pnpm install --frozen-lockfile
PINECODE_BACKEND=http://127.0.0.1:4007 pnpm -C ui dev
```

> 运行时也可在 `data/config.yaml` 中设置 `uiOverwrite` 指向外部静态目录以覆盖内嵌 UI。

### 3.3 契约与客户端代码生成

契约链路为严格单向：

```text
api/contract/*.go                 （唯一权威，手写）
   │  go run . --dump-openapi
   ▼
ui/openapi.huma.json
   │  @hey-api/openapi-ts
   ▼
ui/packages/client/src/heyapi/{types.gen.ts,sdk.gen.ts}
   │  go run . --gen-adapter
   ▼
ui/packages/client/src/heyapi-adapter/routes.gen.ts
```

修改 `api/contract` 后，执行一条命令跑完上述三步：

```bash
pnpm -C ui generate
```

也可分步执行：`pnpm -C ui generate:contract`、`pnpm -C ui generate:api`、`pnpm -C ui generate:adapter`。**禁止**手改生成文件，也不要恢复从前端 OpenAPI 反向生成 Go DTO 的工具。

### 3.4 检查与测试

```bash
# Go 检查与测试（首次无前端构建产物时，需确保 ui/dist/.gitkeep 存在）
go vet ./...
go test ./...
golangci-lint run ./...

# 前端类型检查、Lint 与单测
pnpm -C ui typecheck       # 全 workspace 递归类型检查
pnpm -C ui lint            # ESLint（含 typescript-eslint 类型检查与 solid 规则）
pnpm -C ui lint:fix        # 自动修复可修复的 Lint 问题
pnpm -C ui check           # typecheck + lint
pnpm -C ui test            # Vitest 全量测试
pnpm -C ui test:watch      # Vitest 监听模式
```

单包类型检查示例：

```bash
cd ui/packages/<pkg> && ./node_modules/.bin/tsc --noEmit
```

---

## 4. 目录约定

### 4.1 仓库顶层结构

```text
.
├── main.go                 # 进程入口、CLI 标志与子命令分发（user / open / import-coddy / import-opencode）
├── cli_import.go           # Coddy Agent / OpenCode 历史会话导入子命令
├── local_account.go        # 本地管理员创建（user create-admin）
├── install.go              # 系统服务安装/卸载（--install / --uninstall）
├── tray_open.go            # Windows 服务托盘快速打开项目子命令（open）
├── Makefile                # 构建编排（ui / embed / backend / build / clean）
├── Dockerfile              # 多阶段容器构建（Node 24 -> Go 1.25 -> Alpine 3.21）
├── .golangci.toml          # Go 静态检查与格式化配置（golangci-lint v2）
├── api/                    # HTTP 服务、路由绑定、Huma API 契约与实现
├── internal/               # 仅本仓库内部使用的核心引擎与基础设施
├── model/                  # GORM 数据模型、SQLite 初始化、Redka KV/TTL 与持久化存储
├── service/                # 领域服务层（会话、项目、供应商、余额、用户、验证码等）
├── utils/                  # 应用配置（AppConfig/koanf）与通用工具
├── deploy/                 # 部署模板（docker-compose.yml）
├── licenses/               # 第三方开源许可证文本（配合 THIRD_PARTY_NOTICES.md）
└── ui/                     # SolidJS 前端 pnpm monorepo 及 Go embed 入口
```

### 4.2 后端目录职责

- **`api/`**
  - `api/api_bind.go`、`serve_http.go`、`middleware_gin.go`、`pprof.go`：Gin 路由、SPA 静态托管、中间件与可选回环 pprof。
  - `api/h/`：Huma v2 实例构造（`huma.go`）、统一响应封装与工作台鉴权中间件。
  - `api/contract/`：**API 契约权威定义**（`ops_*.go`、`schemas.go`、`unions.go`、`sse.go`、`hub.go`、`features.go`）。
  - `api/contractimpl/`：契约对应的 HTTP/SSE 处理实现。
  - `api/{user,captcha,compress}/`：工作台账号认证、验证码与请求/响应压缩中间件。
- **`internal/`**（按 7 个顶级子域归组，每个子目录仍是独立 Go package，避免跨层循环依赖）
  - **`core/`**（Agent 核心与策略）：`agent/`、`piagent/`、`piagentcoddy/`、`prompts/`、`instructions/`、`memory/`、`planmode/`、`prewalk/`、`goal/`、`judge/`、`hooks/`、`permission/`、`form/`
  - **`llm/`**（模型协议与统计）：`llm/`（OpenAI / Anthropic / Responses / ACP / 凭证与重试）、`llm/models/`、`llm/clientpreset/`、`llm/statistics/`
  - **`security/`**（安全与隔离）：`redact/`、`shellpolicy/`、`egress/`
  - **`workspace/`**（工具与工作区能力）：`tools/`（`fs` / `shell` / `history` / `lsp` / `web` / `plan` / `question` / `skills` / `subagent` / `todo` / `canvastool` / `memorytool`）、`tooling/`、`codemode/`、`hashline/`、`textenc/`、`formatter/`、`jobs/`、`terminal/`、`snapshot/`、`lsp/`、`mcp/`、`skills/`、`plugins/`、`canvas/`、`webfs/`
  - **`host/`**（宿主机与配置底座）：`platform/`、`config/`、`agentconfig/`、`idgen/`、`kvstore/`、`desktop/`、`servetray/`、`sysmon/`、`doctor/`、`search/`、`version/`
  - **`gateway/`**（IM 外部渠道）：`platform/{feishu,dingtalk,qqbot}`
  - **`migration/`**（历史导入与构建辅助）：`coddyimport/`、`opencodeimport/`、`apidump/`、`routegen/`
- **`model/`**：数据库初始化与各表结构（会话、消息条目、收件箱、供应商、权限、MCP 状态、网关、工作树与账号令牌等）；运行时默认在 `./data/auth.db` 建库。
- **`service/`**：业务服务封装，隔离 HTTP 契约层与数据访问层。

### 4.3 前端目录职责（`ui/`）

- `ui/embed.go`：`//go:embed all:dist` 嵌入前端构建产物。
- `ui/dist/`：嵌入暂存目录，仅跟踪 `.gitkeep`，**严禁提交构建产物**。
- `ui/openapi.huma.json`：后端导出的 OpenAPI 契约快照。
- `ui/patches/`：pnpm 依赖补丁（如 `@pierre/trees`）。
- `ui/packages/`（10 个工作区包 + 测试辅助目录）：
  - `app` (`@opencode/app`)：Web 工作台主应用（路由、会话、输入器、设置、搜索、余额、用量、工作区、个人文件、i18n）
  - `client` (`@opencode/client`)：heyapi 生成客户端、扁平适配器（`heyapi-adapter`）与 Solid 响应式数据层
  - `session-ui` (`@opencode/session-ui`)：会话时间线投影、消息渲染与组件（含 `src/lab/` 活代码 fixtures）
  - `ui` (`@opencode/ui`)：基础 UI 组件库、图标与共享样式（如 `scrollbar.css`）
  - `gui-plugins` (`@opencode/gui-plugins`)：Web GUI 插件渲染器与宿主适配
  - `plugin` (`@opencode/plugin`)：插件接口与类型定义
  - `protocol` (`@opencode/protocol`)：前后端协议辅助类型
  - `schema` (`@opencode/schema`)：事件与数据结构 schema
  - `patchmark` (`@opencode/patchmark`)：差异与标记处理工具
  - `util` (`@opencode/util`)：跨包通用工具（含非安全上下文兼容的 `uuid()`、回合耗时计算等）
  - `test-support`：前端测试公共辅助工具（非发布包）

---

## 5. 代码规范

### 5.1 接口契约与服务端事件规范

1. **命名空间由 `operationId` 派生**：例如 `SessionMessageList` 对应前端 `session.message.list`。修改或新增接口时遵循既有命名层次。
2. **信封解包规则**：
   - `{data: 非数组}` 单值响应 → `unwrap: true`，薄层直接返回 `data`。
   - `{data: 数组}` 列表/分页响应 → `unwrap: false`，保留外层信封以读取 `.data` 与 `.cursor`，不要强行解包。
3. **数组非空与判别器**：
   - 保持 `api/h/huma.go` 中 `huma.DefaultArrayNullable = false` 与 `cfg.CreateHooks = nil`，避免生成可空数组或多余 `$schema` 字段。
   - 联合类型判别字段必须带 `enum:"..."` Go tag，确保 heyapi 生成精确字面量类型。
4. **扁平入参**：前端薄层调用接收扁平对象，由 `heyapi-adapter/call.ts` 按 `routes.gen.ts` 拆分 `path` / `query` / `body`。手写 `*Input` 别名时须同时合并 `path` 与 `body`（如 `SessionPromptData["path"] & SessionPromptRequestBody`）。
5. **流式事件与落库一致性**：
   - 每回合必须先发 `session.step.started`，客户端据此创建 assistant 行；缺失会导致后续 `session.text.delta` 被静默丢弃。
   - 落库消息 ID 必须复用流式阶段生成的 ID，避免刷新后出现重复消息行。
   - 必须持久化回合边界（`idle` 标记），且完整记录 `time.firstToken`、`time.streamed`、`time.completed` 与 `tokens`，否则前端回合耗时与 tok/s 计算会失真。
   - 一次正常流式回合的事件顺序参考：`session.inbox.enqueued` → `inbox.delivered` → `execution.started` → `step.started` → `step.first-token` → `text.started` → `text.delta…` → `reasoning.*` / `tool.*` → `text.ended` → `step.streamed` → `step.ended` → `message.updated` → `execution.succeeded`。
   - `internal/core/piagent/loop.go` 仅在 `event.Partial != nil` 时转发更新；补齐 partial 应在转发侧处理，不要反向侵入 provider 实现。

### 5.2 Go 代码规范

仓库通过 [`.golangci.toml`](.golangci.toml)（golangci-lint v2）实施统一静态检查：

- **格式化与导入分组**：提交前执行 `gofmt -w` / `goimports`。导入严格分为三组：标准库 → 第三方库 → 本地模块（`auth/...`）。
- **禁止 `init()`**：启用了 `gochecknoinits`，所有初始化须在调用点显式完成（如 `main.go` 装配依赖）。
- **错误处理**：
  - 启用 `errcheck`、`errorlint`、`errname`、`nilerr`、`nilnesserr`、`nilnil`。
  - 哨兵错误以 `Err` 开头，自定义错误类型以 `Error` 结尾；使用 `errors.Is` / `errors.As` 和 `%w` 包装错误。
- **资源与并发安全**：
  - 所有 HTTP 响应必须关闭 `resp.Body`（`bodyclose`）。
  - 避免在循环内嵌套创建 `context`（`fatcontext`）；使用 `t.Parallel()` 遵循 `tparallel` 规范。
  - **常驻后台服务统一受监管**：新增常驻后台循环或定时任务必须注册到 `api/supervisor.go` 的原生 `suture.Supervisor`（使用 `funcService` / `periodicService`），由根 `ctx` 统一优雅停机与崩溃重启，禁止手写无监管的裸 `go func()` 无限循环。
- **风格与安全**：
  - 遵循 `govet`、`staticcheck`、`revive`、`gocritic`、`gosec`、`sloglint`、`loggercheck`、`tagalign`（结构体 tag 对齐）、`decorder`（声明顺序）、`exhaustive` / `gochecksumtype`。
  - 确需抑制检查时必须带具体 linter 名称与理由注释（`nolintlint`）。
- **模块解耦**：核心 `internal/` 包不直接依赖数据库层，需要持久化时通过接口由上层注入（参见 `main.go` 中 `mcp.SetStore(model.NewMCPStore())`）。
- **依赖约定**：不要引入需要 CGO 的依赖，保持纯 Go 跨平台编译能力。
- **SQLite WASM 内存、连接池与编译缓存取舍**（`model/sqlite.go`、`model/kv.go`）：
  - 本项目使用 `ncruces/go-sqlite3`（基于 `wazero`），**每条 SQLite 连接对应一个独立的 WASM 线性内存沙箱**，其 `mmap` 内存只涨不缩（不归 Go GC 管，也不响应 `FreeOSMemory`），只有连接 `Close()` 时才会 `munmap` 释放。因此刻意采用以下配置，**不要为了“调优吞吐”随意改回大缓存或长驻多连接**：
    1. **连接级 PRAGMA**：`cache_size(-4096)`（4 MiB/连接，而非 32 MiB/连接）且不开启 `temp_store(2)`（保持默认 `FILE`）。取舍：单人自托管场景下 OS page cache 已覆盖 `auth.db` 热页，适度放小 SQLite 私有页缓存并将大排序落盘，可避免单次大查询/扫表永久撑爆几十 MiB 永不回收的 WASM 线性内存；批导入等一次性重操作可在独立事务/连接上临时放大 `cache_size` 并在完成后恢复。
    2. **连接池收紧与空闲回收**：读池限制 `MaxOpenConns=2`、`MaxIdleConns=1`、`ConnMaxIdleTime=30s`；写连接对**文件库**设置 `ConnMaxIdleTime=2m`（**严禁对 `:memory:` 内存库设置空闲过期**，否则关闭唯一连接会导致内存库丢失）。取舍：牺牲极低频空闲后首条查询的毫秒级重连开销，换取高水位 WASM 连接及时 `Close()` 触发 `munmap` 归还物理内存。
    3. **wazero 运行时配置与磁盘编译缓存**：`configureSQLiteRuntime` 将 64 位单连接 WASM 内存上限设为 128 MiB（32 位 32 MiB），并对文件库启用 `wazero.NewCompilationCacheWithDir(<dbDir>/wasm-cache)`。取舍：占用约 7.5 MiB 磁盘缓存，换取二次及以后重启跳过每次约 100 MiB 的 JIT 瞬时堆分配，并显著缩短冷启动时间。

### 5.3 前端代码规范（TypeScript / SolidJS）

仓库通过 [`ui/eslint.config.js`](ui/eslint.config.js) 与 [`ui/packages/app/AGENTS.md`](ui/packages/app/AGENTS.md) 约束前端质量：

- **TypeScript 与 ESLint 门禁**：
  - 强制内联类型导入：`import { type Foo } from "..."`（`consistent-type-imports`）。
  - 禁止悬空 Promise 与误用异步回调（`no-floating-promises`、`no-misused-promises`）。
  - 刻意未使用的变量或参数统一使用 `_` 前缀（`no-unused-vars`）；使用 `const`/`let`，禁止 `var`。
  - Solid 组件遵循 `eslint-plugin-solid` 响应式规则，优先使用 `createStore` 管理复合状态。
  - **数据请求收口（强制）**：实时流式/会话核心数据统一由 `@opencode/client/solid`（SSE Store）管理；其余所有 REST 查询/轮询/变更统一使用 `@tanstack/solid-query` 配合 `sdk.api.*.queryOptions()` / `sdk.api.*.queryKey()` / `sdk.api.*.mutationOptions()`，禁止新增 `createResource`（ESLint 已设 `no-restricted-imports` 门禁，仅允许极少数本地 Suspense/Blob 边界）或手写 `onMount`/`createEffect` + `loading` 标志拉取接口。
  - 生成目录（`packages/client/src/heyapi/**`、`packages/client/src/heyapi-adapter/*.gen.ts`）豁免 Lint，切勿手改。
- **国际化（强制覆盖上游规则）**：
  - 禁止在生产组件中硬编码用户可见文案，统一走 `language.t(...)` / `language.plural(...)`。
  - **新增或修改界面文案时，必须同时更新 `ui/packages/app/src/runtime/i18n/en.ts` 与 `zh.ts`**（产品面向中文界面，不可只加英文）。
- **非安全上下文兼容（局域网 HTTP）**：
  - 严禁在浏览器代码直接调用 `crypto.randomUUID()`，一律使用 `@opencode/util/uuid` 的 `uuid()`；其他 `[SecureContext]` API（如 `navigator.clipboard`）需提供降级处理。
- **架构、状态边界与渲染稳定性**（详见 `ui/packages/app/AGENTS.md`）：
  - **四层状态管理边界（避免 `machine.ts` 泛滥）**：
    1. 请求状态（拉取、轮询、保存、删除、乐观回滚、重试）→ 一律 `@tanstack/solid-query`（不再手写 `load/save/delete/probe-machine.ts`）。
    2. 控件交互（弹窗、浮层、菜单、下拉、抽屉、拖拽）→ 一律复用已安装的 `@kobalte/core` / `@corvu/drawer` / `@dnd-kit/solid`（不手搓控件状态机，也不叠加 Zag.js）。
    3. 复杂多字段表单（联动校验、脏状态、数组项增删、提交锁）→ 需要时按需引入 `@tanstack/solid-form` + `zod`。
    4. 仅前三层覆盖不住的多阶段复杂交互（如输入队列、流式编辑器、Tab 拖拽、时间线节流、Worker 调度）→ 才写纯函数 `machine.ts` + Vitest；“鼠标 hover 行、弹窗开没开”等单值 UI 状态直接 `createSignal` / `createStore` 一两行搞定；**严禁引入 `XState`**。
  - 渲染期读取异步数据必须防 Suspense 闪烁：`useQuery` 使用 `query.isPending ? undefined : query.data`，存量 `createResource` 检查 `resource.state === "ready" || resource.state === "refreshing"`。
  - **Tailwind v4 主题色板陷阱（强制）**：`ui/packages/ui/src/styles/tailwind/colors.css` 首行声明了 `--color-*: initial;`，**所有默认 Tailwind 色板均已被禁用**（`bg-amber-*`、`bg-emerald-*`、`bg-red-*`、`bg-blue-*`、`bg-sky-*`、`bg-neutral-*`、`bg-white`、`bg-black`、`text-red-*` 等不会生成任何 CSS）。同时严禁臆造不存在的语义 token（例如**不存在** `text-v2-text-text-strong`、`bg-v2-surface-surface-base`、`bg-v2-state-bg-danger-subtle`、`text-text-critical-base` 等——在 `<input>` 上写无效文字色会导致深色主题回退成黑字看不清）。写颜色类前必须核对 `ui/packages/ui/src/styles/tailwind/colors.css`：主文字用 `text-v2-text-text-base`（次级 `text-v2-text-text-muted` / `text-v2-text-text-faint`），背景用 `bg-v2-background-bg-base` / `bg-v2-background-bg-deep` / `bg-v2-background-bg-layer-01`，状态色用 `bg-v2-state-bg-{success,warning,danger,info}`、`text-v2-state-fg-{success,warning,danger,info}`、`border-v2-state-border-{success,warning,danger,info}`；确需纯白/纯黑或自定义色时使用任意值（如 `bg-[#ffffff]`）或带回退的内联 CSS 变量。
  - 禁止硬编码字体族名、禁止随意设置 `scrollbar-width: thin/auto`；时间线虚拟列表注意焦点保护与滚动读写分离。
- **保留依赖与活代码**：
  - 勿删除 `ui/packages/session-ui` 的 `vite` devDependency（支撑 `vite/client` 的 `?raw` 与 `import.meta.glob` 类型）。
  - 勿删除 `ui/packages/session-ui/src/lab/` 下的 fixtures/scenarios。
  - 保持 `ui/packages/app` 为单入口标准 Solid + Vite 应用，不叠加 PWA 或多余构建插件。
  - **Shiki 死分支裁剪（`ui/packages/app/vite.config.ts`）**：全站代码高亮（Diff、Markdown、SSH 编辑器）统一走 `@pierre/highlights` + `OpenCodeTheme`，不走 Shiki；`vite.config.ts` 的 `stubUnusedShiki` 插件在主构建与 Worker 子构建中将 `@pierre/diffs` 不可达的 `shiki/*` 与 `@pierre/theming/themes` 替换为轻量 stub，避免将两份 ~13 MB 的 Shiki 语言/主题包打入 `ui/dist` 及单二进制。若未来确需启用 `preferredHighlighter: "shiki-*"`，移除该插件即可（误触发时会直接抛错提示）。

### 5.4 文件接口的目录边界约定（勿重新添加目录禁区）

PineCode 是单用户自托管的本机工作台，语义与 `reference/opencode` 一致：工作台登录鉴权只负责拦住未认证的网络访问，**认证通过后的文件 API 代表宿主机主人操作本机文件系统**。因此 `/api/fs/*` 与 `/api/experimental/fs/*` 允许浏览、读取、写入宿主机上任意可读目录，**包括 PineCode 自己的运行时数据目录（`./data`，如 `/opt/pinecode/data`）和个人文件目录**。`/api/fs/list?path=/opt/pinecode/data` 返回 200 是预期行为，不是“越权漏洞/鉴权缺口”，不要以“安全加固”为由重新加回工作区 jail 或数据目录拦截。

- **边界只保留一个显式开关**：`PINECODE_FILE_ROOT`。仅当运维显式设置它时，`fileRoot` 才限制文件 API 不能离开该根目录；留空则不限。`WorkspaceRoot` 只是未指定项目时的默认工作目录，不是边界。
- **对齐参考实现**：`reference/opencode/packages/core/src/filesystem.ts` 的 `FileSystem.list` 明确允许列出 location 之外的目录（`Navigation can leave the cwd without activating another Location`）；不存在目录按 `NotFound`（404）处理，不会对合法目录返回 400。
- **为什么老踩坑**：前端 Markdown 行内代码探测会把消息里出现的任意路径（例如 `/opt/pinecode/data`）发到 `/api/fs/list`；后端若对数据目录返回 400，浏览器控制台就会反复刷错。历史提交 `41cd9d0` 曾加过 `WorkspaceRoot` 与 `./data` 两道拦截，`1b844df` 拆掉了 `WorkspaceRoot` 却留下了依赖进程 cwd 的 `filepath.Abs("./data")` 特判，最终在 `/opt/pinecode` 部署下把 `/opt/pinecode/data` 拦成 `400 path overlaps server data directory`。
- **验收基线**：`api/contractimpl/security_regression_test.go` 的 `TestFileRootAllowsProjectOutsideWorkspaceRoot` 断言 `fileRoot(./data)` 必须成功；不要再改回“期望报错”。

---

## 6. 调试与验证要求

改动完成后须达到「跑起来可验证」，而不仅是编译通过：

1. **后端改动**：重新编译并重启服务，验证接口响应（如 `curl -s http://127.0.0.1:4007/api/info` 返回 200），并运行 `go test ./...` 与 `golangci-lint run ./...`。
2. **契约改动**：运行 `pnpm -C ui generate`，并确认 `pnpm -C ui check` 通过。
3. **前端改动**：运行 `pnpm -C ui check` 与 `pnpm -C ui test`，并在真实浏览器确认渲染、控制台无未捕获异常、无错误 toast。
4. **流式 / 时间线改动**：必须实抓 `GET /api/event` SSE 事件流核对事件类型与顺序，并在浏览器验证内容确实流式递增、刷新后不重复且耗时/速率显示准确。
5. **定位原则**：先 `curl` 核对真实响应 JSON 与代码期望字段，再动手修；读 `tsc` 错误原文按错误类别收敛，而非只看报错总数。
6. **进程管理坑**：停止后台服务或无头浏览器时，**不要使用 `pkill -f`**（易误匹配自身 shell 命令行导致任务被杀），应通过 `ss -ltnp` 查端口 PID 或保存 `$!` 精准终止。

---

## 7. Git 提交约定

- **单一职责**：按功能点拆分提交，不要无脑 `git add -A`。
- **提交信息格式**：`type(scope): 中文描述`（如 `feat(gateway): 新增 IM 渠道网关接入与管理设置页`、`fix(api): 持久化回合边界标记`、`chore(contract): 重新生成 OpenAPI 与前端客户端`）。
- **提交前自检**：对修改的 Go 文件执行 `gofmt -w`，确认契约生成文件同步，不提交 `bin/`、`ui/dist/*`（除 `.gitkeep`）、`ui/packages/app/dist/`、`node_modules/`、`data/*.db` 与本地日志文件。
