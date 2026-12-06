# 版本真相单一化 + 清理前后端兼容性逻辑 + 编译管线 + 压缩

规格：`docs/superpowers/specs/2026-12-06-version-truth-design.md`

已定：B1（服务端注入版本 meta）+ C1（插件契约一并删）。待定：E（reference 去留）。

## Tasks

### Task 1: Go 版本事实改为 versioninfo

引入 `github.com/earthboundkid/versioninfo/v2`（`go.mod` / `go.sum`），把 `internal/version` 改成**无状态格式化层**：`Short()` = `versioninfo.Short()`，`Token()` = `Short()` 中的空格换成 `-`。删掉 `Version` / `Revision` 变量和 `Get()`，一并删掉注释里那个不存在的 Makefile（Makefile 在 Task 7 真的出现了）。改完 10 个调用点：

- `internal/llm/kimi_headers.go`、`kimi_auth.go`、`model_list.go`、`responses_openai.go`、`openai.go`、`anthropic.go`、`opencode.go` → `version.Token()`
- `internal/llm/acp_process.go`、`internal/mcp/conn.go` → `version.Token()`

测试：新增 `internal/version/version_test.go`，断言 `Token()` 非空、不含空格、等于 `Short()` 的空格替换结果（UA 里空格会被解析成两个 product token，这条契约值得一个测试）。

验证：`PATH=/usr/local/go/bin:$PATH go build ./... && PATH=/usr/local/go/bin:$PATH go test ./internal/version ./internal/llm ./internal/mcp`

依赖：无。

### Task 2: `/api/info.version` 回真实版本

`api/api_bind.go:196` 把 `Version: config.APIVersion` 改成 `Version: version.Short()`。`config.APIVersion` 只保留 OpenAPI 文档版本身份（`api/h/huma.go:38`、`/api/v1/config`）。

测试：`api/contractimpl/boot_test.go` 已经用 `Deps{Version: "9.9.9-test"}` 起全套契约；确认/补一条 `/api/info` 断言它原样返回注入值。`api_bind.go` 那行接线没有廉价 seam（起全量 router 要 DB 与配置），按项目规则不造测试专用入口，靠 Task 11 的 curl 实证覆盖。

验证：`PATH=/usr/local/go/bin:$PATH go test ./api/contractimpl -run ServerInfo`

依赖：Task 1。

### Task 3: 服务端把版本注入 index.html

`api/api_bind.go` 的 `mountStatic`：根路径 `/` 目前由 `fileServer` 走目录索引，SPA 深链接走 fallback 的 `http.ServeContent`，两条都要注入 `<meta name="pinecode-version" content="…">`（插在 `</head>` 前）。保留 `Last-Modified` / 304 语义（继续用 `http.ServeContent`，内容换成 `bytes.NewReader`）。index.html 里没有 `</head>` 时原样返回，不 panic。

测试（先 RED）：`api/spa_test.go`、`api/static_test.go` 现在按全等断言 body，注入后必然失败——改成断言含 meta 且版本与 `version.Short()` 一致，并把 `/` 也纳入；新增「无 `</head>` 也能 200」的用例。

验证：`PATH=/usr/local/go/bin:$PATH go test ./api -run 'Static|SPA'`

依赖：Task 1。

### Task 4: 前端从 meta 取版本，删掉 package.json 版本的使用

新增 `ui/packages/app/src/runtime/platform/version.ts`：`readBuildVersion()` 读 `<meta name="pinecode-version">`，缺失或空串返回 `undefined`。`entry.tsx` 改用它，删除 `import pkg from "../package.json"`，Sentry release 回退改为 `web@${version ?? "dev"}`。`createWebPlatform` 参数改 `string | undefined`（`Platform.version` 本来就是可选的）。删掉 `env.d.ts` 里已无人使用的 `VITE_OPENCODE_VERSION` 声明。

测试：新增 `ui/packages/app/src/runtime/platform/version.test.ts`，覆盖 meta 存在、缺失、空 content 三种情况。

验证：`zsh -lic 'cd ui/packages/app && ./node_modules/.bin/tsc --noEmit'` 与 `zsh -lic 'cd ui && pnpm -w exec vitest run --project app src/runtime/platform/version.test.ts'`

依赖：Task 3（meta 由服务端产生；文件不重叠）。

### Task 5: 删 app 侧 incompatible

按 C1 清掉界面、状态机分支与文案：

- `runtime/server/health-machine.ts`：删 `{type:"incompatible"}` 变体、`isServerIncompatible`、`selectServerIndicator` 里的分支；`selectServerVersion` 改为无人使用则删
- `runtime/server/plugin-machine.ts`：删 `PluginServerStatus` 的 `incompatible` 与 `stages.incompatible`
- `settings/servers/machine.ts`：`Stage` 与 `reason` 联合去掉 `incompatible`，删对应分支
- `servers/registry/row.tsx`、`servers/registry/plugin-row.tsx`：删图标分支与映射
- `session/server-unavailable-panel.tsx`：`reason` 收窄为 `"unreachable"`
- `session/route-error.tsx`、`session/route.tsx`、`new-session/route.tsx`：删 incompatible 分支
- `session/resolution-machine.ts`：删 `{type:"incompatible"}` 视图与分支
- `home/projects/view.tsx`、`home/sessions/{load-machine,controller,view}.ts(x)`：删 reason 与 tooltip
- `runtime/plugin/host-apis.tsx`、`runtime/plugin/mounted-session.ts`：删 `compatible`
- `runtime/i18n/en.ts`、`zh.ts`：删 `server.row.incompatible`、`session.error.incompatible`、`session.error.incompatible.description`

测试：同步收敛 `health-machine.test.ts`、`plugin-machine.test.ts`、`resolution-machine.test.ts`、`settings/servers/machine.test.ts`、`home/sessions/load-machine.test.ts`；删掉只验证已删行为的用例，保留的用例不得留下不可达分支。

验证：`zsh -lic 'cd ui/packages/app && ./node_modules/.bin/tsc --noEmit'` 与 `zsh -lic 'cd ui && pnpm -w exec vitest run --project app src/runtime/server src/session src/settings/servers src/home/sessions'`

依赖：无（必须在 Task 6 之前）。

### Task 6: 删插件契约里的兼容概念

`ui/packages/plugin/src/gui/registries.ts`：`ServerState` 去掉 `"incompatible"`，`ServerHealth` 去掉 `incompatible?` 与相关注释；`ui/packages/plugin/src/gui/host-apis.ts`：`ServerStatus` 去掉 `compatible`。检查 `ui/packages/gui-plugins` 与文档中是否还有引用。

测试：这是纯类型契约，无运行时行为；由类型检查与构建把关（不为类型删除造测试）。

验证：`zsh -lic 'cd ui && pnpm typecheck'`（全部包）与 `zsh -lic 'cd ui && pnpm build'`

依赖：Task 5。

### Task 7: 编译管线 Makefile

新增根 `Makefile`，目标：`ui`（`pnpm install --frozen-lockfile` 按需 + `pnpm -C packages/app build`）、`embed`（把 `ui/packages/app/dist` 同步到 `ui/dist`，`UI_DIST`/`UI_EMBED_DIR` 可覆盖，同步前清空目标目录）、`backend`（`go build -trimpath -o bin/pinecode .`）、`build`（ui → embed → backend）、`clean`（清两个 dist 与 `bin/`）。Node 24 通过 `zsh -lic` 取得，与 AGENTS.md 一致。`.PHONY` 齐全，`help` 目标列出用法。

测试：`make backend` 在没有 `ui/dist` 产物时也要成功（依赖 Task 8 的占位）；`make embed` 连续跑两次不留旧文件。

验证：`make clean && make backend && ls -l bin/pinecode`，`make help`

依赖：无（与 Task 8 互为前置，Task 8 里的 embed 目录约定先落）。

### Task 8: 前端内嵌进二进制

`ui/embed.go` 改为 `//go:embed all:dist`，`Root` = 剥掉 `dist/` 前缀的 FS，删除 `Static` 与对 `ui/reference` 的导入（reference 的目录删除在 Task 9）。`ui/dist/.gitkeep` 入库；`.gitignore` 增加 `ui/dist/*` 与 `!ui/dist/.gitkeep`。`mountStatic` 的默认 FS 语义不变（`uiOverwrite` 优先，其次 `ui.Root`），没有 index.html 时保持 404。Dockerfile 加 node 构建阶段并改用 `make`；`.github/workflows/auto-build.yml` 去掉注释掉的下载步骤，改为构建前端后再编 Go。

测试：`go test ./api -run 'Static|SPA'` 继续覆盖 `uiOverwrite` 路径；新增一条断言「内嵌 FS 里存在 index.html」的测试（`make ui` 之后），或在 CI 里用 `make build` 兜住——二选一，不造仅测试用的 seam。

验证：`make clean && make build && ./bin/pinecode --help`，以及 `strings bin/pinecode | grep -c pinecode-version`

依赖：Task 7。

### Task 9: 拆分并删除 `ui/reference`

定案（见规格 E）：

1. 新建 `ui/pages/`，把 4 个还在服役的页面搬进去：`admin.html`、`reset-password.html`、`oauth-authorize.html`、`oauth-callback.html`，加它们仍在用的 `assets/{tailwind.min.css,vue.global.prod.js}`；页面内 `/assets/...` 路径不变。
2. `admin.html` 去掉已被 `settings/account.tsx` 覆盖的三个面板：用户管理、创建用户、密码已重置；保留管理员登录、第三方登录配置、OAuth 应用、审计日志。
3. `ui/embed.go`：`//go:embed all:dist all:pages`，`Root` 改为 overlay FS（`dist` 优先、`pages` 兜底），`uiOverwrite` 仍最优先；URL 不变。
4. 删除 `ui/reference/` 整目录（含 `index.html`、`embed.go`、`embed_test.go`）。
5. 删注册端点链：`api/user/user.api.go` 的 `user-signup` op 与 handler、`signupInput`/`signupOutput`、`api/user/user.dto.go` 的 `UserSignupRequest`、`service/audit` 的 `ActionUserSignup`，连同相关测试。**保留** `RegisterOpen`（`service/oauth/oauth.go:402` 自动注册、`main.go:72` 告警、`/api/v1/config` 与 `/api/v1/ui/config` 的 `registerOpen` 字段）。
6. 删端点后重跑 `pnpm generate`，刷新 `ui/openapi.huma.json`、heyapi 客户端与 `routes.gen.ts`。

测试：`ui/reference/embed_test.go` 随目录删除；新增 `ui/embed_test.go` 断言 overlay 能同时解析 `index.html`（来自 dist）与 `admin.html`（来自 pages），且 `pages` 不遮蔽 dist 同名文件；注册端点删除后 `api/user` 的测试相应收敛（不得留下只测已删行为的用例）。

验证：`grep -rn "ui/reference" --include="*.go" .` 为 0；`go build ./... && go test ./...`；`zsh -lic 'cd ui && pnpm generate'` 后 `git status` 只有预期的生成文件变化；浏览器访问 `/oauth/authorize?...` 与 `/reset-password.html`、`/admin.html` 均 200 且 JS 无报错。

依赖：Task 8。

### Task 10: 压缩中间件（响应 + 请求）

新增 `api/compress`（gin 中间件），在 `api_bind.go` 中间件链前段挂载。响应按 `Accept-Encoding` 协商 zstd > gzip，`Vary: Accept-Encoding`；可压缩类型且 ≥512B 才压；跳过 SSE、204/304/206、`Content-Range`、已有 `Content-Encoding` 与不可压缩类型；支持 `http.Flusher`，写入器池化。请求侧对 `Content-Encoding: gzip|zstd` 解压后交给下游并清头，解压体上限 64MiB（超限 413），未知编码 415。依赖 `github.com/klauspost/compress/zstd`。

测试：新增 `api/compress/*_test.go`——协商顺序、无 `Accept-Encoding` 不压、SSE 不压且首字节即时、PNG 不压、304/206 不压、gzip/zstd 请求体往返、未知编码 415、超限 413。

验证：`PATH=/usr/local/go/bin:$PATH go test ./api/compress`，以及 Task 11 里的 curl 实证。

依赖：Task 3（index.html 注入与压缩叠加顺序）。

### Task 11: 全量回归与实证

- Go：`make build` 后 `PATH=/usr/local/go/bin:$PATH go build ./... && PATH=/usr/local/go/bin:$PATH go test ./...`
- 前端：`zsh -lic 'cd ui && pnpm typecheck'`、`zsh -lic 'cd ui && pnpm test'`（与基线对比，基线失败要单列）
- 起后端，`curl -s localhost:4007/api/info` 校验 `version`；`curl --compressed -sI localhost:4007/` 看压缩头；`curl -N localhost:4007/api/event` 看 SSE 不被压
- Chromium 打开 `/` 与关于页：无 uncaught exception，关于页版本等于 `/api/info.version`

依赖：Task 1-10。

## Review Focus

1. **UA 形态**：`Token()` 是唯一合法形态吗？有没有漏改的 header（`X-Msh-Version`、ACP/MCP 的 version 字段）。
2. **注入的覆盖路径**：`/`、`/index.html`、SPA 深链接、`uiOverwrite` 指向没有 index.html 的目录、index.html 无 `</head>`。
3. **删 incompatible 后的残留**：`packages/app/src/home/sessions` 的 reason 是否还有别的生产者；`settings/servers/machine.ts` 的 `reason` 联合类型是否变成单值而该收窄为不变量。
4. **本地构建的版本字符串**：`(devel)` 是否可能在某个界面露头（`versioninfo.Version` 绝不能直接展示）。
5. **构建**：`make backend` 在没编前端时能过；`make embed` 连跑两次不残留；`UI_EMBED_DIR` 改道时 embed 目录干净；Docker/CI 真正走了前端构建。
6. **压缩**：SSE 不被缓冲也不压；`Range` 与 304 不被破坏；注入 + 压缩叠加；解压上限防 zip bomb；`Vary` 头齐全。
7. **基线对比**：`pnpm test` 与 `pnpm typecheck` 的既有失败不得因为这次改动增加。

## 验收对照

| 规格验收项 | 覆盖任务 |
| --- | --- |
| `/api/info.version` = `versioninfo.Short()` | 2、11 |
| UA / MCP / ACP 不再是 `dev`、不含空格 | 1 |
| 关于页版本 = 同部署 `/api/info.version`，dev 下显示 dev | 3、4、11 |
| `incompatible` 分支清空（含插件契约） | 5、6 |
| `make ui/embed/backend/build` 各自可用，dist 可改道并内嵌 | 7、8 |
| `ui/reference` 拆分删除：admin/重置/OAuth 两页抽出，注册端点下线，契约重新生成 | 9 |
| 响应 zstd/gzip、请求解压、SSE 不受影响 | 10、11 |
| Go 与前端全量回归 | 11 |
| 起服务 + 浏览器实证 | 11 |
