# 版本真相单一化 + 清理前后端兼容性逻辑

## 目标

1. 版本数字只有一个来源：`github.com/earthboundkid/versioninfo/v2`（读 `debug.BuildInfo`），Go 侧与 Web UI 显示同一个值。
2. 删除「前端判定某版本服务端不兼容」这条逻辑——产品不做前后端分离，它从未真正生效，只是一片死界面。

## 现状（证据）

三处互不相干的数字：

| 位置 | 值 | 代码 |
| --- | --- | --- |
| `/api/info.version` | `1.0.0` | `api/api_bind.go:196` 传 `config.APIVersion` → `contractimpl.Deps.Version` → `boot.go` `serverInfo()` |
| 出站 UA / MCP / ACP `clientInfo.version` | `dev` | `internal/version.Version`，注释里的 Makefile 不存在，CI/Dockerfile 只传 `-s -w` |
| 设置 → 关于 / Sentry release | `2.4.4` | `ui/packages/*/package.json`（opencode 上游继承），`entry.tsx:54` |

`internal/version` 从未进入 `/api/info`；`config.APIVersion` 同时是 OpenAPI 文档版本（`api/h/huma.go:38`），被复用成了「程序版本」。

`incompatible` 的来源与出口：

- 唯一生产端是 GUI 插件上报的 `ServerState`（`plugin-machine.ts:119`）。`/api/info` 探活只会回 `healthy | unauthorized | unreachable`（`health.ts:127`），永远不可能 incompatible。
- 消费端却有 6 处界面：服务器行警告图标（`servers/registry/row.tsx:42`）、项目行 tooltip（`home/projects/view.tsx:473`）、会话错误页（`session/route-error.tsx`、`session/route.tsx:95`）、新会话页（`new-session/route.tsx:71`）、设置页 reason（`settings/servers/machine.ts:72`）、插件 API `compatible`（`runtime/plugin/host-apis.tsx:593`、`mounted-session.ts:106`），外加 3 条中英文案。

UI 的服务方式（影响方案选择）：`ui/embed.go` 明确写了前端「is mounted from disk, not embedded」；`mountStatic`（`api/api_bind.go:263`）用 `uiOverwrite` 目录，未配置时回退到 `ui/reference` 的 legacy 页面。因此「服务端嵌入 UI」在代码层面还不成立，但**部署上二进制与 dist 一起发**，服务端仍是唯一可信的版本源。

## 非目标

- 不改 `apiVersion` 作为 OpenAPI 文档版本的用途。
- 不动后台 service 的 health **协议**兼容检查（`packages/schema/src/machine.ts:80`、`packages/client/src/service-probe.ts:25`）——那是运行时熔断协议，不是发布版本。
- 不统一品牌与模块名（`auth`、`@opencode/*`、`Coddy` UA、`Auth Service` 标题）。单独立项。
- 不加更新检查、升级提示、遥测。

## 方案

### A. 版本来源

选定 `versioninfo`，删掉 `internal/version` 自己维护的状态：

- `/api/info.version` = `versioninfo.Short()`。
- 出站身份（LLM UA、MCP `clientInfo`、ACP `clientInfo`）= 同一值，空格换 `-`（UA 里的空格会被 RFC 7231 解析成两个 product token）。
- 各构建形态的真实取值：本地 `go build` → `rev abc1234`；有未提交改动 → `rev abc1234-dirty`；`go install ...@v1.2.3` → `v1.2.3`；Docker（无 `.git` 的上下文）→ `devel`。
- 保留 `internal/version` 作为**无状态格式化层**（`Short()` / `Token()`），避免 10 个调用点各自拼字符串；它不持有任何版本数据，事实仍来自 versioninfo。
- 顺带修正 `internal/version` 里关于 Makefile 的谎话注释。

### B. UI 从哪里取版本（需要你选）

| 方案 | 做法 | 代价 |
| --- | --- | --- |
| **B1 注入 HTML**（推荐） | `mountStatic` 返回 index.html 时注入 `<meta name="pinecode-version" content="...">`；`entry.tsx` 同步读 meta，删掉 `pkg.version` 的使用 | 改静态服务路径和一个 Go 测试；`vite dev` 下无 meta → 显示 dev（诚实） |
| B2 探活取值 | 关于页等就读当前连接服务器的 `/api/info` 版本（信号量），删除 `platform.version` | 不需要服务端改动；但首帧与致命错误页拿不到版本 |
| B3 构建期注入 | `pnpm build` 先跑 Go 拿版本写进生成文件 | UI 构建强耦合 Go 工具链，且 dist 与二进制仍可能不同步 |

### C. 兼容性清理范围（需要你选）

- **C1 连插件契约一起删**：`ServerState` 去掉 `"incompatible"`，`ServerHealth.incompatible?` 去掉，插件 API `ServerStatus.compatible` 去掉；app 侧 6 处界面、3 条文案、相关状态机分支与测试一并删。破坏第三方 GUI 插件对 `compatible` 的读取。
- **C2 只删 app 内部**：插件契约保留字段但无人消费，app 侧界面/状态机/文案照 C1 删。

## 验收标准

1. `/api/info.version` 等于 `versioninfo.Short()`；`/api/info.apiVersion` 不存在（文档版本仍走 `/api/v1/config`）。
2. 出站 UA、MCP `clientInfo.version`、ACP `clientInfo.version` 不再是 `dev`，也不含空格。
3. 关于页显示的版本 === 同一套部署里 `/api/info.version`；`vite dev` 下显示 dev 而不是 `2.4.4`。
4. `grep -rn "incompatible" ui/packages/app/src` 在清理后只剩后台 service 协议相关（若 C1，则 `ui/packages/plugin/src` 也为 0）。
5. `go build ./...` 与 `go test ./...` 绿；`zsh -lic 'cd ui && pnpm typecheck'` 与 `pnpm test` 相对基线无新增失败。
6. 起后端：`curl /api/info` 200 且版本正确；Chromium 打开首页与关于页无 uncaught exception。

## 风险

- `versioninfo.Version` 在本地构建是 `(devel)`，**绝不能直接展示**，必须走 `Short()`。
- 注入 index.html 要保留 `Last-Modified` / 304 语义（现在用 `http.ServeContent`）。
- 删插件契约是破坏性变更，需要确认没有仓库外的插件依赖 `compatible`。

## 追加需求（第二轮）

### D. 编译管线：后端 / 前端 / dist 落位 / 内嵌

现状：

- 仓库没有 Makefile（`internal/version/version.go` 注释里的 `make print-version` 从未存在）。AGENTS.md 教的是手工 `go build -o /tmp/pinecode-run/pinecode .`。
- 前端产物在 `ui/packages/app/dist`（vite `assetsDir: "_assets"`，`sourcemap: true`），但**没有进入二进制**：`ui/embed.go` 只嵌 `ui/reference`，注释明说 app「mounted from disk」。
- `mountStatic` 优先用 `uiOverwrite` 目录，为空则回退到 reference 的 legacy 页面。
- Dockerfile 与 `.github/workflows/auto-build.yml` 都只编 Go，CI 里那个「Get UI Resources」步骤是注释掉的。

方案：新增根 `Makefile`，四个可单独调用的目标 + 一个总装：

| 目标 | 作用 |
| --- | --- |
| `make ui` | `pnpm install --frozen-lockfile`（按需）+ `pnpm -C packages/app build` → `ui/packages/app/dist` |
| `make embed` | 把 dist 同步到内嵌目录 `ui/dist`（`UI_DIST` / `UI_EMBED_DIR` 可覆盖） |
| `make backend` | `go build -trimpath -o bin/pinecode .` |
| `make build` | `ui` → `embed` → `backend` |
| `make clean` | 清 `ui/packages/app/dist`、`ui/dist/*`（保留占位）、`bin/` |

`ui/embed.go` 改为 `//go:embed all:dist`，`Root` 是剥掉 `dist/` 前缀的 FS；删 `Static`（只有 `ui.Root` 一个消费者）。为让「没编前端也能 `go build`」，`ui/dist/.gitkeep` 入库，`.gitignore` 加 `ui/dist/*` + `!ui/dist/.gitkeep`。没有 UI 时保持现在的 404 语义（不造假页面）。
Dockerfile 改成 node 阶段构建前端 + Go 阶段嵌入；CI 改调 `make`（或等价步骤），不再依赖注释掉的下载步骤。

约束：Node 必须是 24（AGENTS.md），Makefile 里走 `zsh -lic`，与文档一致；`make backend` 不要求 `ui/dist` 已有产物。

### E. 删除 `ui/reference`（已核实并定案）

逐个页面对照新前端的结果：

| 页面 | 新前端是否已有 | 去向 |
| --- | --- | --- |
| `index.html`（登录/注册/管理入口，Vue 68KB） | 登录 ✅ `WorkbenchAuth`；注册 ❌（全仓 `signup` 零调用） | **删**，注册功能一并下线 |
| `admin.html`（管理员登录/用户管理/第三方登录配置/OAuth 应用/审计日志，Vue 83KB） | 用户管理 ✅ `settings/account.tsx`；第三方登录配置 ❌、OAuth 应用 ❌、审计日志 ❌ | **抽出保留**，去掉用户管理、创建用户、密码重置三个面板 |
| `reset-password.html`（邮件令牌重置） | ❌ SPA 只有登录后改密 | **抽出保留** |
| `oauth-authorize.html`（OAuth 服务端同意页） | ❌ | **抽出保留**（`api_bind.go:109` 仍 302 到这里） |
| `oauth-callback.html`（OAuth 客户端回调） | ❌ | **抽出保留**（`/api/v1/oauth/callback/{provider}` 的落地页） |

做法：

- 新建 `ui/pages/`（`//go:embed all:pages`），放 `admin.html`、`reset-password.html`、`oauth-authorize.html`、`oauth-callback.html` 与它们仍在用的 `assets/{tailwind.min.css,vue.global.prod.js}`；页面里的资源路径保持 `/assets/...` 不变。
- `ui/embed.go` 的 `Root` 变成 overlay：`dist` 优先、`pages` 兜底（`uiOverwrite` 仍最优先），URL 不变。
- 删除 `ui/reference/` 整目录（含 `embed.go`、`embed_test.go`）。

连带的下线 API（只删因删页面而失去唯一消费者的部分）：

- `api/user/user.api.go` 的 `user-signup` op（`Path: /api/v1/user/signup`，OperationID `user-signup`）、`signupInput`/`signupOutput`/`userSignupHandler`、`api/user/user.dto.go` 的 `UserSignupRequest`、`service/audit` 的 `ActionUserSignup` 及其测试。
- `utils.AppConfig.RegisterOpen` **保留**：`service/oauth` 的自动注册（`service/oauth/oauth.go:402`）与 `main.go:72` 的启动告警仍在用；对外配置项 `/api/v1/config`、`/api/v1/ui/config` 里的 `registerOpen` 也保留（字段语义改为「OAuth 自动注册」）。
- 删端点后必须重跑 `pnpm generate`，刷新 `ui/openapi.huma.json`、heyapi 客户端与 `routes.gen.ts`。

不删的 API：`/api/v1/admin/audit`、`/api/v1/admin/oauth/clients`、`/api/v1/admin/oauth/providers`、`/api/v1/oauth/clients` —— 它们由保留下来的 admin 页消费。

### F. 压缩：响应 + 请求，zstd 优先 gzip 兜底

现状：没有任何压缩中间件；`klauspost/compress` 不在依赖里（只有间接的 `cpuid`）。

方案：新增 `api/compress`（gin 中间件，装在 `api_bind.go` 中间件链的前段）：

**响应**
- 按 `Accept-Encoding` 协商：`zstd` > `gzip` > 不压；设 `Content-Encoding` + `Vary: Accept-Encoding`。
- 首字节时决定是否压缩：可压缩类型（`text/*`、`application/json`、`application/javascript`、`image/svg+xml`、`application/wasm`、`font/*` 除外按需）且体量 ≥ 512B。
- 跳过：`text/event-stream`（SSE 不能缓冲）、状态 204/304/206、已有 `Content-Encoding`、`Content-Range`、不可压缩类型（图片/字体/zip）。
- 支持 `http.Flusher`（流式接口仍可用）与写入池（`sync.Pool`）。
- 与 Task 3 的 index.html 注入叠加：注入先写，压缩后包。

**请求**
- `Content-Encoding: gzip|zstd` 时包一层解压 reader 交给下游，并清掉该头；解压后大小上限（默认 64MiB，`http.MaxBytesReader` 语义），超限返回 413。
- `identity` 或未知编码：未知编码返回 415，不静默当明文。

非目标：前端不主动压请求体（浏览器默认不压），本期只保证服务端能接受。

验收（压缩）：
1. `curl --compressed -sI` 看到 `content-encoding: zstd` 或 `gzip`，`vary: Accept-Encoding`；不带 `Accept-Encoding` 时无压缩头。
2. `/api/event` 的 SSE 响应不带 `Content-Encoding`，且首个事件不延迟。
3. `curl --data-binary @x.gz -H 'Content-Encoding: gzip'` 能被处理器正确读到明文。
4. 未知 `Content-Encoding` → 415；超限解压体 → 413。

## Review Focus

1. UA 里的空格/连字符：是否所有出站路径都用了 token 形式。
2. 注入失败路径：`uiOverwrite` 指向没有 index.html、或 index.html 无 `</head>` 时不 panic。
3. 删 `incompatible` 后，`settings/servers/machine.ts` 的 `reason` 联合类型与 `home/sessions/load-machine.ts` 的 reason 是否还有别的生产者。
4. 状态机测试：删分支后是否留下不可达 case 或重复覆盖。
5. 构建：`make backend` 在没编前端时能过；`make build` 后 `strings bin/pinecode | grep pinecode-version` 与 `ui/dist` 内容一致；`UI_EMBED_DIR` 指到别处时 embed 目录不残留旧文件。
6. 压缩：SSE 不被缓冲/不压；`Range` 与 304 不被破坏；`index.html` 注入 + 压缩同时生效；解压上限防 zip bomb。
