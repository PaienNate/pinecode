# PineCode 全量代码审查报告

> **审查基线**：`master` @ `ffb9890`（Go 后端 ~610 个源码文件 + Solid 前端 10 个 Workspace 包 ~2,095 个 TS/TSX 文件）  
> **审查原则**：所有结论均经源码调用链逐行交叉核实及自动化工具实测验证，并已排除 [TODO.md](TODO.md)、[review-fix-report.md](docs/review-fix-report.md) 与 [2026-12-09-port-handoff.md](docs/superpowers/plans/2026-12-09-port-handoff.md) 中已明确记录为待办/不做的设计取舍（历史修复不完整的项仍予以列出）。

---

## 一、自动化基线体检结果

| 检查项 | 执行命令 / 范围 | 结果 | 关键发现 |
| --- | --- | --- | --- |
| Go 格式与静态分析 | `gofmt -l` / `go vet ./...` / `golangci-lint run ./...` | **通过** | 0 格式差异，0 静态分析告警 |
| Go 全量单测与 `-race` 竞态 | `go test ./...` 及核心并发包 `go test -race` | **通过** | 现有用例全部通过（未覆盖到的 `/prewalk` 并发路径存在真实 Data Race，见 **H-10**） |
| 契约与客户端同步度 | `api/contract` → [openapi.huma.json](ui/openapi.huma.json) → [routes.gen.ts](ui/packages/client/src/heyapi-adapter/routes.gen.ts) | **一致** | 自 `006b3d2` 后 `api/contract` 无漂移；但部分联合体缺 `enum` 标签（见 **M-05**） |
| 前端全包类型检查 | `zsh -lic 'cd ui && pnpm run typecheck'`（10 个包） | **通过** | 0 TypeScript 编译错误 |
| 前端生产打包 | `vite build` | **通过** | 构建成功，存在 3 处动态/静态混用导致的 `[INEFFECTIVE_DYNAMIC_IMPORT]` 拆包失效提示 |
| 前端全量单测 | `vitest run`（530 文件 / 5,424 用例） | **单跑全绿** | 全量高并发负载下 [module.test.ts](ui/packages/app/src/runtime/plugin/module.test.ts#L26)（单跑耗时 ~1.23s）偶发触及默认 5,000ms 超时 |
| 前端 ESLint | `pnpm run lint` | **失败（11 Errors）** | 相比 [TODO.md](TODO.md#L150) 记录的 `0 errors / 330 warnings`，近期提交新增 **11 处 `error` 级违规**（另有 323 条 `solid/reactivity` warning，见 **M-14**） |
| 中英双语词条对齐 | 全仓 `en.ts` vs `zh.ts` 键扫描 | **存在缺漏** | `gui-plugins` 下 `btw`、`sources` 缺失整份 `zh.ts`，`file`（缺 7 键）与 `review`（缺 5 键）漏翻中文；`app` 的 `zh.ts` 残留 80 条已废弃 `desktop.*` 词条（见 **M-13**） |
| 容器构建与 Git 仓库卫生 | [Dockerfile](Dockerfile)、[.dockerignore](.dockerignore)、`git ls-files` | **构建必败 / 污染** | `Dockerfile` 漏拷 `ui/patches` 与 `ui/tsconfig.json` 致 `docker build` 必败；`.dockerignore` 排除 `.git` 致版本号退化为 `"devel"`；Git 误跟踪 52.4 MB 编译二进制 `auth` 与 `genadapter`（见 **M-01**） |

> [!CAUTION]
> 本次审查共确认 **8 项 Critical（P0）致命问题**、**20 项 High（P1）高危问题**、**16 项 Medium（P2）中危问题**与 **8 项 Low（P3）工程卫生问题**。其中 **C-01 ～ C-05** 涉及一键远程代码执行（RCE）、任意目录递归删除（`os.RemoveAll`）、普通用户垂直越权接管管理员、API Key 明文泄露与 SSRF，建议在任何联网或多人环境部署前优先修复。

---

## 二、Critical（P0）致命缺陷：高危安全漏洞与核心功能阻断

### C-01. 默认 `noAuth: true` + `corsAllowOrigins: "*"` 且缺 `Origin`/`Host`/回环校验，导致任意网页一键跨域 RCE，且容器默认无法访问
- **位置**：[app_config.go](utils/app_config.go#L148-L162)、[serve_http.go](api/serve_http.go#L22-L27)、[api_bind.go](api/api_bind.go#L59-L64)、[middleware_gin.go](api/middleware_gin.go#L18-L52)、[workbench.go](api/h/workbench.go#L16-L22)、[main.go](main.go#L40)
- **问题与根因**：
  1. **本机运行期间任意恶意网页可跨域调用工作台执行 RCE**：`defaultConfig()` 默认开启 `NoAuth: true` 与 `CorsAllowOrigins: "*"`。当 `noAuth == true` 时，`ProtectWorkbench` 直接放行，完全跳过 `SameOrigin(r)` 与 `Host` 头校验；同时 `corsMiddleware` 返回 `Access-Control-Allow-Origin: *` 并回显任意 `Access-Control-Request-Headers`。开发者在本地运行服务时，浏览器打开任意外部网页（或通过 DNS Rebinding 访问 `127.0.0.1:4007`）即可跨源请求 `/api/session/{id}/shell` 执行任意系统命令并读取全部密钥。
  2. **非 `:4007` 端口或前置代理下全网无鉴权裸奔**：`--no-auth` 帮助文案承诺「仅在回环地址禁用工作台登录」，但 `noAuthListenAddress` 仅硬编码判断 `if addr == ":4007"` 才改写为 `"127.0.0.1:4007"`，无任何 `RemoteIP().IsLoopback()` 请求级校验。一旦 `serveAt` 改为 `":4008"`、`"0.0.0.0:4007"` 或前置局域网反向代理（如 Vite Dev Server），代码执行接口即对局域网/公网无鉴权开放。
  3. **Docker 开箱无法连接**：容器内首次启动生成默认 `config.yaml`（`noAuth: true`, `serveAt: ":4007"`），被改写监听容器内 `127.0.0.1:4007`，导致 `docker run -p 4007:4007` 从网桥转发的流量全部被拒绝连接。
- **修复建议**：
  1. 将 `defaultConfig()` 的 `CorsAllowOrigins` 默认改为 `""`（前后端同源嵌入式服务无需默认开启通配 CORS）。
  2. `noAuthListenAddress` 使用 `net.SplitHostPort` 解析任意端口；`noAuth` 模式下在中间件层强制校验：(a) 直连对端 `IsLoopback()`；(b) `Host` 头主机名仅限 `127.0.0.1` / `localhost` / `[::1]`（防 DNS Rebinding）；(c) 所有写请求或带 `Origin` 头请求必须通过 `SameOrigin(r)`。
  3. 容器镜像默认应关闭 `noAuth`（进入前端已实现的首次引导建号流程）并监听 `0.0.0.0:4007`。

---

### C-02. `/api/v1/admin/*` 管理接口全部误挂 `AdminOrUserTokenMiddleware` 且未校验 `IsAdmin`，任意普通用户可提权接管管理员
- **位置**：[middleware.go](api/h/middleware.go#L262-L303)、[admin.api.go](api/user/admin.api.go#L23-L105)、[admin.api.go](api/user/admin.api.go#L290-L318)、[oauth.admin.api.go](api/oauth/oauth.admin.api.go#L21-L73)、[oauth_server.admin.go](api/oauth_server/oauth_server.admin.go#L21-L89)、[audit.api.go](api/audit/audit.api.go#L21-L33)
- **问题与根因**：数据库与服务层区分了 `UserModel.IsAdmin`（例如开放注册或第三方 OAuth 新建用户默认 `IsAdmin: false`，自助 OAuth 客户端强制 `Trusted: false`），但全部 `/api/v1/admin/*` 路由挂载的 `AdminOrUserTokenMiddleware` 在验证普通用户 Token 有效后**未检查 `u.IsAdmin`**。任意普通用户均可调用 `POST /api/v1/admin/user/grant-admin/{self}` 将自己提权为管理员，或调用 `POST /api/v1/admin/user/password-reset/{adminID}` 重置管理员密码并从响应 `Body.Password` 直接读取新明文密码。
- **修复建议**：将 `/api/v1/admin/*` 切换到专用的 `AdminUserOrTokenMiddleware`：当未命中静态 `adminTokens` 而走用户 Token 时，强制校验 `u.IsAdmin == true`，否则返回 `403 Forbidden`。

---

### C-03. 客户端可控 `SessionID` 未做路径校验，级联删除时触发 `os.RemoveAll` 任意目录删除与 Plan Mode 沙箱逃逸
- **位置**：[ops_session.go](api/contract/ops_session.go#L158-L168)、[session.go](api/contractimpl/session.go#L108-L118)、[session.go](api/contractimpl/session.go#L223-L255)、[planmode.go](api/contractimpl/planmode.go#L31-L33)、[prompt.go](api/contractimpl/prompt.go#L287-L301)
- **问题与根因**：
  - `POST /api/session` 允许请求 JSON Body 自定义 `id` 与 `parentID`，原样落库而未做任何字符或路径段校验。
  - `localRoot(sessionID)` 直接执行 `filepath.Join(os.TempDir(), "pinecode-local", sessionID)`。攻击者只需先创建合法父会话 `parent_ok`，再通过 JSON Body 创建子会话 `{"id": "../../path/to/target", "parentID": "parent_ok"}`（无需经过 URL 路由参数），随后请求 `DELETE /api/session/parent_ok`：级联删除从数据库查出子会话 `rid` 后执行 `os.RemoveAll(localRoot(rid))`，即可**递归删除服务进程权限内的任意宿主机目录**（包括 `./data` 数据库目录、源码仓或 `~/.ssh`）。同时在只读 Plan Mode 下也可借此逃逸 `local://` 写入任意目录。
- **修复建议**：在 `sessionCreate` 与 `service/session.Create` 入口严格限制自定义 `ID` 格式（如 `^[A-Za-z0-9_-]{1,128}$`，拒绝 `.`、`..`、`/`、`\`）；并在 `localRoot(sessionID)` 内断言 `filepath.Base(sessionID) == sessionID`（或对 `sessionID` 做 SHA-256 hex 映射目录名）。

---

### C-04. 多用户体系下工作台接口、SSE 总线与个人文件无 `user_id` 隔离，且 `GET /api/provider` 明文返回 LLM `APIKey`
- **位置**：[provider.go](api/contractimpl/provider.go#L133-L151)、[hub.go](api/contract/hub.go#L77-L118)、[personal_files.go](api/contractimpl/personal_files.go#L17-L44)、[workbench.go](api/h/workbench.go#L16-L38)
- **问题与根因**：
  1. **明文泄露密钥**：`providerDTO` 对 `BalanceToken` 做了布尔脱敏，却在第 141、150 行将 `row.APIKey` 与 `HTTPHeaders` 原样明文放入 `GET /api/provider` 响应体返回给任意已登录客户端。
  2. **多用户完全无隔离**：整个 `api/contractimpl` 从未读取 `h.GetUserInfo(ctx)`。在多账号或开启 `registerOpen` 时，所有登录用户共享同一 SSE 广播总线（实时接收他人对话流）、同一套会话/项目/Shell/MCP，且 `personalRoot(_ string)` 忽略用户身份让所有人共用同一个 `PINECODE_PERSONAL_FILE_ROOT` 目录。
- **修复建议**：立即在 `providerDTO` 中脱敏 `APIKey` 与敏感 `Headers`（改为 `hasAPIKey` 或掩码，编辑未重填时保留原值）；`personalRoot` 按 `user.ID` 拆分子目录；若工作台定位为单所有者，应在 `ProtectWorkbench` 中仅允许管理员/Owner 访问 `/api/*`，否则需在 `Session`/`Project`/SSE Hub 补齐 `user_id` 隔离。

---

### C-05. `webfetch` 存在 SSRF 绕过（DNS Rebinding 二次解析、环境代理绕过、特殊保留 IP 段漏拦）
- **位置**：[webfetch.go](internal/tools/web/webfetch.go#L106-L138)、[url_allow.go](internal/tools/web/url_allow.go#L63-L111)
- **问题与根因**：
  1. **DNS Rebinding（TOCTOU）**：`ValidateFetchURL` 先用 `LookupIPAddr` 校验一次 IP 后即丢弃结果，随后 `http.Client` 复用 `http.DefaultTransport` 建连时**二次独立解析 DNS**，短 TTL 重绑定域名可绕过校验直连 `127.0.0.1:4007` 或云元数据 `169.254.169.254`。
  2. **代理与网段遗漏**：`DefaultTransport` 默认走 `HTTP_PROXY` 绕过本地 IP 校验；`checkIPAllowed` 未要求 `IsGlobalUnicast()`，漏放了 `0.0.0.0/8`（Linux 下等效访问本机端口）、`240.0.0.0/4`、IPv4 兼容 IPv6（`::127.0.0.1`）及 NAT64 `64:ff9b::/96`；且 `webfetch` 默认归类为免审批的 `read` 权限，提示词注入可直接静默触发。
- **修复建议**：为 `webfetch` 构造独立 `http.Transport{Proxy: nil}`，在自定义 `DialContext` / `net.Dialer.Control` 中直接校验最终建连的 `netip.Addr.Unmap()`（必须 `IsGlobalUnicast() && !IsPrivate()` 并拦截 `0.0.0.0/8`、`100.64.0.0/10`、`64:ff9b::/96` 等 RFC 6890 保留前缀）。

---

### C-06. Anthropic 并行工具调用未合并相邻 `user` 消息必现 HTTP 400，且 `piagentcoddy` 丢弃无明文 `ReasoningSignature`
- **位置**：[anthropic.go](internal/llm/anthropic.go#L430-L459)、[kimi_anthropic.go](internal/llm/kimi_anthropic.go#L124-L131)、[anthropic_thinking.go](internal/llm/anthropic_thinking.go#L199-L203)、[provider.go](internal/piagentcoddy/provider.go#L233)、[provider.go](internal/piagentcoddy/provider.go#L438-L443)
- **问题与根因**：
  1. **Anthropic 并行 `tool_use` 必报 400**：`splitMessages` 与 `kimiAnthropicProvider.request` 对每条 `RoleTool` 和 `RoleUser` 均 `append` 独立 `user` 消息。当 Claude 单步发出 ≥2 个并行工具调用时，生成 `[assistant(tool_1, tool_2), user(result_1), user(result_2)]`，违反 Anthropic 要求同一轮全部 `tool_result` 必须合并在紧随其后的**同一条 `user` 消息**内的协议约束，100% 返回 HTTP 400（同理提醒注入与压缩摘要紧邻 `RoleUser` 也会连出两条 `user` 消息，且无参工具 `tc.InputJSON == ""` 会序列化出 `"input": null` 触发 400）。
  2. **丢失思考签名**：`builder.message()` 仅在 `if response.Reasoning != ""` 时保存 `ThinkingSignature`。当 Gemini 2.5/3（工具调用 `thoughtSignature`）、OpenAI Responses（无 summary 的加密 reasoning）或 Anthropic（`redacted_thinking`）返回无明文思考文本的签名时，签名被静默丢弃，下一轮回放必触发上游 HTTP 400。
- **修复建议**：在 Anthropic 转换器中合并相邻 `user` 消息的内容块（且保持 `tool_result` 块在前），空 `inputMap` 初始化为 `map[string]any{}`；将 `piagentcoddy/provider.go:L438` 改为 `if response.Reasoning != "" || response.ReasoningSignature != ""`。

---

### C-07. 首次运行「连接提供商」引导条（`ProviderTip`）仍打开已退役 `/api/integration/*` 弹窗，新用户提交必报 404
- **位置**：[tip.tsx](ui/packages/app/src/providers/connect/tip.tsx#L52-L66)、[controller.ts](ui/packages/app/src/providers/connect/controller.ts#L400-L445)、[usage-exceeded-dialogs.tsx](ui/packages/app/src/session/usage-exceeded-dialogs.tsx#L114-L126)
- **问题与根因**：首次安装尚未添加供应商时，首页与新建会话页底部展示 `<ProviderTip>`。点击后第 56 行动态加载的是上游遗留的 `<DialogConnectProvider>`，其全链路请求已退役的 `/api/integration/*` 接口（服务端 `TestConsoleRoutesAreNotMounted` 明确不挂载），导致新用户顺着主界面唯一引导入口填 API Key 提交必报 404。
- **修复建议**：将 `ProviderTip.open` 改为打开 PineCode 原生的 `<AddProviderDialog>`（[add-dialog.tsx](ui/packages/app/src/settings/providers/add-dialog.tsx)）或打开设置页 `providers` 标签页，并清理 `usage-exceeded-dialogs.tsx` 中的遗留入口。

---

### C-08. 标题模型 `title-model.ts` 与 `configured.ts` 未对齐服务端带前缀的 `ModelInfo.id`，保存双拼前缀致自动生成标题失败
- **位置**：[title-model.ts](ui/packages/app/src/settings/models/title-model.ts#L48-L70)、[title-model.ts](ui/packages/app/src/settings/models/title-model.ts#L115-L121)、[configured.ts](ui/packages/app/src/providers/models/configured.ts#L30-L40)
- **问题与根因**：服务端 `modelDTO` 返回的 `ModelInfo.id` 已带供应商前缀（如 `"prov_1/gpt-4o"`）。`943fbea` 仅修复了 `formatConfigModelSelection`，遗漏了同文件的 `formatTitleModelRef` 与 `parseTitleModelRef`：在弹窗选中标题模型保存时，前端拼接出双前缀 **`"prov_1/prov_1/gpt-4o"`** 写入 `config.yaml`，后端生成会话标题时将 `"prov_1/gpt-4o"` 当作上游 `apiModel` 发送导致 LLM 报错失败；反之若手工在 `config.yaml` 写入合法的 `"prov_1/gpt-4o"`，`parseTitleModelRef` 与 `configured.ts` 字符串分支拆出无前缀 `"gpt-4o"`，在前端模型表中查不到记录。
- **修复建议**：`formatTitleModelRef` 先剥离重复的 `${ref.providerID}/` 前缀再拼装；`parseTitleModelRef` 与 `configured.ts` 字符串分支统一输出目录键格式 `modelID: `${providerID}/${bareModel}``。

---

## 三、High（P1）高危缺陷：沙箱越界、并发竞态、崩溃死锁、XSS 与状态机失步

### 3.1 后端安全与沙箱边界

- **H-01. 文件 API 与迁移导入未受 `WorkspaceRoot` 约束，且 `sessionShell` 绕过权限与安全 Hook**
  - **位置**：[files.go](api/contractimpl/files.go#L24-L49)、[migration.go](api/contractimpl/migration.go#L126-L145)、[convert.go](internal/coddyimport/convert.go#L814-L835)、[shell_http.go](api/contractimpl/shell_http.go#L52-L126)
  - **根因与修复**：`Deps.fileRoot` 未校验 `WorkspaceRoot` / `PINECODE_FILE_ROOT`，客户端可通过 `location[directory]` 或绝对路径读写宿主机任意文件（含 `./data/config.yaml`、`auth.db` 及 `PINECODE_PERSONAL_FILE_ROOT`）；`coddyimport` 的 `readImagePart` 未限制 `part.FilePath` 在 `bundleDir` 内即调用 `os.ReadFile` 导入媒体库；`POST /api/session/{id}/shell` 未经过 `permissionSet` 与 `PreToolUse` Hook 直接执行 `sh -c`。需统一收口工作区根目录白名单，限制迁移仅读 `bundleDir` 内资源，并为 HTTP Shell 接入权限与 Hook 门禁。

- **H-02. Cookie 写操作 `Authorization: Basic` CSRF 绕过及第三方 / MCP OAuth 登录 CSRF**
  - **位置**：[workbench.go](api/h/workbench.go#L45-L53)、[middleware.go](api/h/middleware.go#L89-L116)、[oauth.api.go](api/oauth/oauth.api.go#L31-L68)、[mcp.go](api/contractimpl/mcp.go#L231-L266)
  - **根因与修复**：`cookieWriteAllowed` 见 `Authorization` 头非空即跳过 `SameOrigin(r)`，但 `getToken` 遇到 `Basic ` 前缀却忽略该头并回退使用 `Authorization` Cookie 鉴权；此外 `/api/v1/oauth/callback` 的 `state` 未绑定浏览器 Cookie，`/api/mcp/{name}/auth/callback` 完全未生成/校验 `state`。应仅在实际采用非 Cookie 凭证时豁免 `SameOrigin`，并为两处 OAuth 流程绑定短期 `HttpOnly` 会话 `state`。

- **H-03. `provider.Update` 允许改 `BaseURL` 外发窃取旧 `APIKey`；OAuth Server 禁用客户端后已签发 Access Token 仍有效**
  - **位置**：[provider.go](service/provider/provider.go#L149-L217)、[token.go](service/oauth_server/token.go#L162-L177)、[client.go](service/oauth_server/client.go#L80-L87)、[client.go](service/oauth_server/client.go#L212-L229)
  - **根因与修复**：与 `ProbeModels` 不同，`provider.Update` 允许不重传密钥即把 `BaseURL` 改为攻击者地址，下次刷新模型或对话时服务端会把库内明文 `APIKey` 和 `HTTPHeaders` 发往攻击者服务器；OAuth Server 在 `ValidateAccessToken` 时未检查 `client.Enabled`（禁用客户端或重置密钥时也未吊销已签发 Token，且 `AccessTokenTTL`/`RefreshTokenTTL` 无上限可致 `time.Duration` 乘法溢出）。需在改 `BaseURL` 时要求重传凭据，在 `ValidateAccessToken` 中校验客户端启用状态并限制最大 TTL。

- **H-04. `mcp.Save` 将 `${ENV_VAR}` 占位符展开为明文密钥写回仓库 `.pinecode/mcp.json`**
  - **位置**：[manage.go](internal/mcp/manage.go#L184)、[manage.go](internal/mcp/manage.go#L349-L362)、[config.go](internal/mcp/config.go#L346-L360)
  - **根因与修复**：`resolveIncoming` 回填 `"<redacted>"` 字段时调用 `buildDeclaration`，将原文件中的 `${ENV_VAR}` 按服务端当前进程环境变量展开为明文后落盘写入 `.pinecode/mcp.json`（易被提交进 Git）。编辑保存链路必须使用不执行 `expand`/`expandHome` 的原始声明解析，仅在运行时 `Load` 阶段展开环境变量。

- **H-05. 文件工具未解析软链接目标可绕过 `external_directory`/`Confined` 沙箱，且权限通配符可被 `./` 相对路径绕过**
  - **位置**：[paths.go](internal/tools/fs/paths.go#L9-L14)、[toolpaths.go](internal/tools/fs/toolpaths.go#L15-L61)、[read.go](internal/tools/fs/read.go#L94-L106)、[rule.go](internal/permission/rule.go#L75-L89)、[agentconfig.go](internal/agentconfig/agentconfig.go#L216-L228)
  - **根因与修复**：`ResolvePath` 仅做词法 `filepath.Join` 而底层写操作跟随软链接，工作区内软链接指向外部文件即可绕过 `external_directory` 审批，且 `read`/`grep`/`list` 未检查 `env.Confined`；`permission.Policy.Evaluate` 未对路径做 `filepath.Clean`，传入 `./.env` 或 `a/../.env` 即可绕过 `.env* -> Deny` 规则；`Config.Ruleset()` 遇到拼写错误的 `effect`（如 `"denied"`）静默丢弃整条规则。应对祖先链执行 `EvalSymlinks` 校验真实路径，匹配权限前规范化路径，并在配置校验期拒绝非法 `effect`。

- **H-06. `zstd.Decoder` 池并发读 `Request.Body` 竞态与 512 MiB 内存放大，及多个公开接口无界 Map（OOM DoS）与未鉴权邮件轰炸**
  - **位置**：[compress.go](api/compress/compress.go#L38-L44)、[compress.go](api/compress/compress.go#L68-L85)、[captcha.go](service/captcha/captcha.go#L131-L145)、[email.api.go](api/email/email.api.go#L31-L38)、[user.api.go](api/user/user.api.go#L203-L262)、[security.go](service/user/security.go#L26-L90)
  - **根因与修复**：`zstd.NewReader(nil)` 默认派生后台解码协程且窗口上限 512 MiB，请求提前终止（如 401/422）归还 `sync.Pool` 前未调用 `decoded.Reset(nil)`，导致后台协程并发读已回收的 `Request.Body`（Data Race）及协程/内存泄漏；`GET /api/v1/captcha/generate` 未检查 `Captcha.Enabled`，`POST /api/v1/email/send-code` 免登录无验证码可对任意外部邮箱轰炸，且验证码/邮件码/密码重置/登录限流 4 个内存 Map 均无容量上限（登录限流还可跨 IP 恶意锁死管理员账号）。需为 `zstd.NewReader` 配置 `WithDecoderConcurrency(1)`、`WithDecoderLowmem(true)`、`WithDecoderMaxWindow(maxRequestBytes)` 并在归还前 `Reset(nil)`；为 `send-code` 加登录鉴权，校验 `Captcha.Enabled`，并为所有内存限流表加上容量上限与 `(ip, account)` 维度。

### 3.2 后端契约、SSE 事件流与并发运行时

- **H-07. `contract.wrap()` 跳过 `Normalize()` 可输出违规 `null` 数组；`claimPrompts` 发事件漏传必填 `"id"`**
  - **位置**：[contract.go](api/contract/contract.go#L46-L52)、[prompt_settings.go](api/contractimpl/prompt_settings.go#L41-L45)、[admission.go](api/contractimpl/admission.go#L538-L544)
  - **根因与修复**：`wrap()` 仅在桩路径调用 `Normalize(&zero)`，已实现 Handler 返回 `nil` slice（如 `listTemplates`）时直接序列化出 `"data": null`，违反 `DefaultArrayNullable = false` 契约；`claimPrompts` 直接调 `PublishEvent` 而非 `PublishTypedEvent`，漏掉必填顶层 `"id"`。应在 `wrap()` 返回 `typed` 前统一调用 `Normalize(typed)`，并将 `claimPrompts` 改为 `PublishTypedEvent`。

- **H-08. 4 条回合退出路径 `session.execution.*` 与 `idle` 边界失衡；`sessionGenerate` 双倍累加缓存与推理 Token**
  - **位置**：[admission.go](api/contractimpl/admission.go#L392-L396)、[admission.go](api/contractimpl/admission.go#L443-L480)、[prompt.go](api/contractimpl/prompt.go#L220-L266)、[commands.go](api/contractimpl/commands.go#L301-L317)、[generate.go](api/contractimpl/generate.go#L60-L69)
  - **根因与修复**：(1) Goal 失败 `retry` 分支在已发 `execution.started` 后未落库 `idle` 也未发 `failed` 直接 `continue`；(2) 回合已结算 `succeeded` 后若 `finishGoal` 报错，`wakePrompts` 补发未落库的第二条 `execution.failed`；(3) `finishEarly` 空队列退出未写 `idle` 与 `time_idle`；(4) 空闲执行斜杠命令 `finishSlashPrompt` 无 `started` 却单发未落库的 `execution.succeeded`，污染前端时间线耗时测量；(5) `sessionGenerate` 未调用 `disjointUsage` 拆分 `InputTokens`/`OutputTokens`，双倍计入 `CachedInputTokens` 与 `ReasoningTokens` 且漏发 `session.usage.updated`。需统一回合结算状态机并复用 `disjointUsage`。

- **H-09. 子代理 `runMember` 漏调 `runs.acquire` 会话互斥锁、中断丢行与状态误标；溢出重试遗留孤儿 `step.started`**
  - **位置**：[subagent.go](api/contractimpl/subagent.go#L189-L212)、[subagent.go](api/contractimpl/subagent.go#L408-L412)、[subagent.go](api/contractimpl/subagent.go#L472-L474)、[subagent.go](api/contractimpl/subagent.go#L545-L555)、[loop.go](internal/piagent/loop.go#L282-L290)
  - **根因与修复**：`runMember` 未获取 `in.runs.acquire(runCtx, in.child.ID)` 即直接 `begin`，用户点进子会话发消息/压缩/回滚会与子代理并发交错写库；子代理在首块内容前被中断时缺少 `prompt.go:L970` 的空消息兜底落库，且父会话中断未同步标记 `childRun.markAborted()` 导致误报 `"failed"`；流式中途触发 `ContextOverflow` 自动压缩重试时未关闭前一次已发出的 `session.step.started`，在前端遗留悬挂空行。需补齐 `acquire`/`release`、中断落库与父子取消传播，并在溢出重试前补发失败结束事件。

- **H-10. `prewalkCommand` 无锁读写 `run.prewalk`（真实 Data Race），且 `/prewalk restart` 绕过 `selectModel` 版本纪元**
  - **位置**：[prewalk.go](api/contractimpl/prewalk.go#L751-L774)、[prewalk.go](api/contractimpl/prewalk.go#L842)、[runs.go](api/contractimpl/runs.go#L211-L228)
  - **根因与修复**：`runs.attach` 在 `run.handoffMu` 保护下写 `run.prewalk`，而 `prewalkCommand` 第 760–773 行未加 `handoffMu` 直接读 `run.prewalk` 并调 `PromoteManual()`；`/prewalk restart` 绕过 `d.Runs.selectModel` 直接写库，未递增 `selection.epoch`。需全程加 `run.handoffMu` 并走 `selectModel` 提交。

- **H-11. `piagent` 并行工具缺 `recover()` 与错误路径 `wg.Wait()`、`Agent.Subscribe` 退订越界、V4A `apply_patch` 越界 Panic**
  - **位置**：[loop.go](internal/piagent/loop.go#L948-L999)、[loop.go](internal/piagent/loop.go#L1181-L1196)、[agent.go](internal/piagent/agent.go#L290-L301)、[patch_v4a.go](internal/tools/fs/patch_v4a.go#L145-L203)
  - **根因与修复**：(1) `executeToolCallsParallel` 派生的工具子协程无 `recover()`，且第 `i` 个工具准备报错提前 `return` 时未 `wg.Wait()` 等待前序已启动协程，外层关闭 `stream` 后触发 `send on closed channel` 崩溃；(2) `Agent.Subscribe` 退订闭包捕获固定切片下标 `index`，乱序或重复退订触发 slice 越界或误删其他监听器；(3) `computeV4AReplacements` 对带 `@@ context` 的纯新增 hunk 忽略 `lineIndex` 强置文件末尾，后续 hunk 若修改前部行会导致逆序应用越界 panic。需补齐子协程 `recover()` 与 `defer wg.Wait()`，`Subscribe` 改用单调 ID 退订，`patch_v4a` 使用 `lineIndex` 并排序校验不重叠。

- **H-12. 截断/中止的残缺 `ToolCall.Arguments` 落库序列化失败、悬空 `ToolCalls` 永久锁死会话 400、以及工具图片被丢弃**
  - **位置**：[loop.go](internal/piagent/loop.go#L788-L802)、[provider.go](internal/piagentcoddy/provider.go#L152-L196)、[provider.go](internal/piagentcoddy/provider.go#L447-L453)
  - **根因与修复**：流式截断的半截 JSON 存入 `json.RawMessage` 后导致 `json.Marshal` 报错；回合在输出 `ToolCall` 后被中止时未写入配对 `ToolResultMessage`，下次对话原样回放悬空 `tool_use` 导致 Anthropic/OpenAI 永久返回 400；`ToLLMMessages` 转换 `ToolResultMessage` 时只调用 `textOf` 静默丢弃了 `read` 和 MCP 工具返回的全部 `piagent.ImageContent`。需校验 `json.Valid` 兜底 `{}`、在回放或中止结算时为悬空 `ToolCall` 补齐合成错误 `ToolResult`、并向支持多模态的模型传递工具图片。

- **H-13. MCP `Pool` 并发双拨号泄漏子进程与空闲误杀、`hooks.Runner` 超时管道死锁与截断 Fail-Open、`form`/`permission` 取消竞态**
  - **位置**：[pool.go](internal/mcp/pool.go#L499-L546)、[pool.go](internal/mcp/pool.go#L748-L777)、[stdio.go](internal/mcp/stdio.go#L58)、[runner.go](internal/hooks/runner.go#L137-L161)、[runner.go](internal/hooks/runner.go#L233-L252)、[service.go](internal/form/service.go#L176-L238)、[service.go](internal/permission/service.go#L160-L172)
  - **根因与修复**：(1) `Pool.connectionFor` 未复用 `dialing` 单飞锁导致并发工具调用双启 stdio 子进程并泄漏旧进程，且无 `inFlight` 计数使长耗时工具执行中途被 `idleTimer` 强杀（Windows `KillTreeOnClose` 在 `Start()` 前调用 `cmd.Process == nil` 失效）；(2) `hooks.Runner.Run` 未脱离进程组也未设 `WaitDelay`，超时钩子派生的子进程持 stdout 不放会永久挂死回合，且 JSON 输出超 64KB 被截断后静默 Fail-Open 放行；(3) `form`/`permission` 的 `CancelSession` 只删 map 未通知等待 channel，且 `form.take` 先删后验 `sessionID` 再放回存在复活泄漏竞态。需逐项补齐单飞与 `inFlight` 计数、进程组回收与截断 Fail-Closed、以及锁内校验与 channel 唤醒。

### 3.3 前端安全（XSS）、状态机与核心交互

- **H-14. 前端两处 XSS：`.html`/`.svg` 文件预览生成主站同源 `blob:` URL 逃逸沙箱；`webfetch` 卡片未拦截 `javascript:` 链接**
  - **位置**：[artifact.ts](ui/packages/gui-plugins/src/file/artifact.ts#L101-L117)、[artifact-view.tsx](ui/packages/gui-plugins/src/file/artifact-view.tsx#L724-L741)、[tool-renderer.tsx](ui/packages/session-ui/src/tools/tool-renderer.tsx#L2019-L2045)、[explore.tsx](ui/packages/session-ui/src/timeline-next/tools/explore.tsx#L76-L101)
  - **根因与修复**：`blobUrlFromContent` 在主窗口为 `.html` 和 `.svg` 创建 `blob:http://<pinecode-origin>/...`，用户右键「在新标签页中打开框架/图片」即脱离 `<iframe sandbox>` / `<img>`，以主站同源权限执行任意脚本调用 `/api/*`；两处 `webfetch` 渲染器未校验 `url` 协议直接赋给 `<a href={url()}>`，在等待审批或失败态下可点击执行 `javascript:`。应将 SVG 改为 `data:image/svg+xml`、HTML 预览改为 `<iframe srcdoc=... sandbox=...>`，并为 `webfetch` 校验 `http:` / `https:` 协议。

- **H-15. 排队消息 `queue.ts` 的 `rewrite()` 未处理原消息已被投递（404）竞态，导致剩余旧消息漏取消并重复执行两次**
  - **位置**：[queue.ts](ui/packages/app/src/session/composer/queue.ts#L380-L422)
  - **根因与修复**：`rewrite()` 先把全部新副本入队，再循环 `inbox.cancel(item.id)` 删除旧消息。若旧队首 `A` 恰好在此时被后端 worker 认领执行，`inbox.cancel(A)` 返回 404 未捕获直接跳出循环，导致原队列后续的 `B` 未被取消且刚入队的 `A'`/`B'` 均留在队列中，`A` 和 `B` 被完整执行两遍。应在取消循环内逐项 `try/catch`：遇到 404 继续取消其余旧项，并立即调用 `inbox.cancel(moved[item.id])` 撤回已投递项的重复副本。

- **H-16. 401 退登时弹窗穿透遮挡登录页、`QueryClient` 跨账号缓存残留、并发 401 验证码请求风暴及管理员角色徽章错误**
  - **位置**：[app.tsx](ui/packages/app/src/app.tsx#L89-L95)、[entry.tsx](ui/packages/app/src/entry.tsx#L103-L113)、[workbench-auth.tsx](ui/packages/app/src/runtime/server/workbench-auth.tsx#L45-L96)、[account.tsx](ui/packages/app/src/settings/account.tsx#L21-L29)、[account.tsx](ui/packages/app/src/settings/account.tsx#L384-L386)
  - **根因与修复**：`DialogProvider` 与 `QueryProvider` 位于 `WorkbenchAuth` 外层，401 退回登录态时已打开的设置/账号模态弹窗仍留在屏幕上锁死焦点，且切换账号登录后 `QueryClient` 旧账号缓存未清空；`onUnauthorized` 在 `await` 验证码接口前未同步切出 `"ready"` 状态，并发 401 会触发十余次验证码风暴；`account.tsx` 裸 `fetch` 漏发 401 事件，且用户列表写死 `auth.memberRole` 把管理员也显示为“成员”。应将 `DialogProvider`/`QueryProvider` 移入已认证子树（或在退登时清空弹窗与 `queryClient.clear()`），为 `loginScreen` 加同步单飞状态切换，并修正 `account.tsx` 的 401 派发与 `user.isAdmin` 徽章判断。

- **H-17. MCP 弹窗 `DialogMcpEditor` 表单模式在 `onInput` 实时反解重格式化 `<Textarea>`，删除分隔符即清空整行且光标跳尾**
  - **位置**：[editor-dialog.tsx](ui/packages/app/src/settings/mcps/editor-dialog.tsx#L72-L91)、[editor-dialog.tsx](ui/packages/app/src/settings/mcps/editor-dialog.tsx#L409-L483)
  - **根因与修复**：`headers`、`env`、`args` 的 `<Textarea value={...}>` 直接绑定从 JSON 反序列化出的 `formatKeyValues()`，并在每次按键 `onInput` 时用 `parseKeyValues`（丢弃无 `:`/`=` 的行）写回 JSON，导致退格删掉 `:` 或 `=` 的瞬间整行消失且多行中间编辑光标跳到末尾。需为表单文本框维护独立的本地草稿 signal，仅在切模式或 `onBlur`/提交时规范化回显。

- **H-18. 历史会话迁移页 `SettingsMigration` 完成后首页/侧栏不刷新，且轮询单次报错即永久卡死 UI**
  - **位置**：[migration.tsx](ui/packages/app/src/settings/migration/migration.tsx#L85-L155)
  - **根因与修复**：迁移完成仅调用了 `data.project.sync()`，未调用侧栏与首页依赖的 `server.ctx.sync.project.refresh()` 与 `queryClient.invalidateQueries()`，关掉设置页后看不到任何新导入项目与会话；`setInterval(..., 500)` 无防重入且 `.catch(() => stopPolling())` 遇到单次网络抖动即停表却保留 `status === "running"`，界面永久锁死；`runImport` 缺同步提交锁。应补齐 `sync.project.refresh()` 与 `invalidateQueries()`，改用串行 `setTimeout` 轮询并增加错误恢复与同步防重锁。

- **H-19. 前端错误守卫未兼容 Huma 状态码致 503 重试失效与 422 详情丢失；`Sources` 按旧版 Markdown 解析致 `websearch` 来源 100% 丢失**
  - **位置**：[errors.ts](ui/packages/client/src/promise/errors.ts#L53-L70)、[call.ts](ui/packages/client/src/heyapi-adapter/call.ts#L34-L44)、[sources.ts](ui/packages/session-ui/src/sources/sources.ts#L100-L118)
  - **根因与修复**：`isServiceUnavailableError` / `isForbiddenError` / `isInvalidRequestError` 仅检查 `_tag`，无法识别后端 Huma 返回的无 `_tag` RFC 9457 错误，导致 `context/catalog.ts:L77` 的 503 重试永远不触发，且 `ContractError` 忽略 `payload.errors` 数组使 422 退化为 `"validation failed"`；`sources.ts` 仍按上游 `## [title](url)` 解析 `websearch` 输出，而 Go 后端返回 JSON `{"results":[...]}`，导致 `SourcesChip` 与 `SourcesTab` 永远为空。需补齐 HTTP 状态码匹配与 `payload.errors` 提取，并在 `sources.ts` 复用 `parseWebSearchOutput`。

- **H-20. 子代理失败状态反转与多子代理行空白；Hashline `REM`/`MV`/空文件 `write` 渲染为 `0 files` 及流式负数删除行**
  - **位置**：[event-row.tsx](ui/packages/session-ui/src/timeline-next/event-row.tsx#L21-L39)、[facts.ts](ui/packages/session-ui/src/timeline/facts.ts#L438-L450)、[facts.ts](ui/packages/session-ui/src/timeline/facts.ts#L548-L559)、[run-machine.ts](ui/packages/session-ui/src/tools/run-machine.ts#L148-L166)、[apply-patch-file.ts](ui/packages/session-ui/src/components/apply-patch-file.ts#L20-L29)、[tool-renderer.tsx](ui/packages/session-ui/src/tools/tool-renderer.tsx#L2788-L2914)、[tool-renderer.tsx](ui/packages/session-ui/src/tools/tool-renderer.tsx#L3163-L3183)
  - **根因与修复**：(1) `facts.ts` 的 `shells()` 只过滤 `kind === "shell"` 丢弃 `"subagent"`，使 ≥2 个子代理归组的 `TimelineEventRow` 渲染为空；后端子代理失败返回 `metadata.status: "failed"`，前端 `metadata.status !== "completed"` 将其误判为后台运行态显示「已启动」或「已完成」；(2) `changedFileDiff` 要求 `additions > 0 || deletions > 0`，过滤掉了 `REM`/`MV` 与 0 字节文件；流式半截区间 `PUT 15.=2` 算出 `-12` 负删除行；独立 `edit` 只取首个文件、独立空内容 `write` 渲染为空 `<div>`。需补齐子代理失败态与聚合统计，放行 `added`/`deleted`/重命名文件并夹紧非负行数。

---

## 四、Medium（P2）中危缺陷：构建部署、契约细节、数据一致性与兼容性

| 编号 | 模块与位置 | 问题描述与根因 | 修复建议 |
| --- | --- | --- | --- |
| **M-01** | 构建与仓库卫生<br>[Dockerfile](Dockerfile#L9-L30)<br>[.dockerignore](.dockerignore#L1) | 1. `Dockerfile` 漏复制 `ui/patches`（`@pierre/trees` 补丁）与根 `ui/tsconfig.json`（6 个子包 `extends`），`docker build` 必败；<br>2. `.dockerignore` 排除 `.git` 致 `version.Short()` 恒为 `"devel"`，且 `upx` 压缩含 `go:embed` 的二进制放大启动内存并以 `root` 运行；<br>3. Git 仓库直接跟踪了根目录编译产物 `auth`（48.9 MB）与 `genadapter`（3.5 MB）。 | `Dockerfile` 补齐 `COPY ui/patches` 与 `ui/tsconfig.json`，用 BuildKit `--mount=type=bind,source=.git` 保留版本印记，移除 `upx` 并切换非 root 用户；`git rm --cached auth genadapter` 并加入 `.gitignore`。 |
| **M-02** | 静态资源服务<br>[api_bind.go](api/api_bind.go#L105-L106)<br>[api_bind.go](api/api_bind.go#L310-L345) | 1. `mountStatic` 打开路径成功即交给 `http.FileServer`，未检查 `!info.IsDir()` 且未屏蔽隐藏文件，访问 `/assets/` 会暴露目录列表（`UIOverwrite` 下还会暴露 `.env`/`.git`）；<br>2. 未使用 [webfs.go](internal/webfs/webfs.go#L20-L32) 固定 MIME 类型，Windows 注册表将 `.js` 映射为 `text/plain` 时 ES Module 拒绝加载导致整站白屏；`index.html` 未设 `Cache-Control: no-cache`；<br>3. `/oauth/authorize` 重定向对 `RequestURI()` 做字面 `TrimPrefix`，路径含 URL 编码时拼坏跳转地址。 | `mountStatic` 仅对普通非隐藏文件调用 `FileServer`，接入 `webfs.ContentType`，为 `index.html` 设置 `Cache-Control: no-cache`；OAuth 跳转改用 `c.Request.URL.RawQuery` 拼接。 |
| **M-03** | 数据库连接池与索引<br>[sqlite.go](model/sqlite.go#L43-L65)<br>[access_token.go](model/access_token.go#L8-L12)<br>[session_entry.go](model/session_entry.go#L12-L16)<br>[project.go](service/project/project.go#L145-L169) | 1. `AccessTokenVerify`（每请求必调）、`UserGet`、`audit.Query` 等纯读热路径全部调用单连接写池 `GetDB()` 而非 `GetReadDB()`，写事务期间阻塞所有并发读；<br>2. `auth_access_tokens(user_id, expired_at)` 及 OAuth 各表 `expires_at` 缺索引；`idx_session_entry_seq` 非唯一索引；`project.persist` 与带 ID 的 `session.Create` 事务外先查后插存在并发唯一冲突；`sqliteDSN` 未转义路径中 `#`/`?`/`%`。 | 纯读查询切至 `GetReadDB()`；补齐索引并将 `(session_id, seq)` 升为 `uniqueIndex`；Upsert 改用 `clause.OnConflict`；`sqliteDSN` 转义特殊路径字符。 |
| **M-04** | 用户软删除、附件去重与凭据权限<br>[user.go](service/user/user.go#L321-L339)<br>[oauth.go](service/oauth/oauth.go#L373-L400)<br>[file.go](service/attachment/file.go#L113-L133)<br>[user.api.go](api/user/user.api.go#L263-L303) | 1. `UserDelete` 软删除仍占用 `username`/`email_key` 唯一索引且残留 `OAuthBindingModel`，导致同名/同邮箱无法重建、原 OAuth 账号再次登录报 500（`OAuthBindingModel` 还缺 `(provider, provider_uid)` 复合唯一索引）；<br>2. 附件按 `<hash>_<size>` 跨用户共享物理文件，`UploadFiles` 写库失败时 `Remove(targetPath)` 会误删他人已上传的同内容文件；<br>3. `./data` 以 `0755` 创建且库内明文存密钥；密码重置在已存在邮箱发送失败时返 `500 + err.Error()` 造成邮箱枚举与 SMTP 信息泄露；图形验证码用 `math/rand`。 | 删除用户时清理 OAuth 绑定并释放唯一键；附件仅在新建且无其他引用时回滚物理文件；收紧 `./data` 为 `0700`/`0600`；密码重置对外统一返 `200`；验证码改用 `crypto/rand`。 |
| **M-05** | 契约判别器与跨栈字段失配<br>[schemas.go](api/contract/schemas.go#L861-L948)<br>[prewalk.go](api/contractimpl/prewalk.go#L73-L97)<br>[prewalk.go](api/contractimpl/prewalk.go#L955)<br>[ops_filesystem.go](api/contract/ops_filesystem.go#L23) | 1. `JobInfo` 5 个分支的 `Kind`/`Status` 及全部 `*ErrorEncoded.Tag` 缺 `enum:"..."` 标签，前端 TS 退化为 `string`；<br>2. `session.prewalk.decision.reported` 后端发 `string`、前端声明 `boolean`；`prewalk.armed`/`.disarmed` 的 `target.id` 未带 `<providerID>/` 前缀；`ShellNotFoundError` 后端发 `id`、前端读 `shellID`；`formAlreadySettled` 返回 404 而非 409；<br>3. `ExperimentalFsWriteOp` 未设 `RequestBody.Required = false`，无法保存 0 字节空文件；`humaUnavailable` 返回无状态码裸 error（500 而非 503）。 | 补齐 `enum` 标签后重跑 `pnpm generate`；对齐 `reported`、`ModelRef.ID`、`ShellNotFoundError`、409/503 状态码，并放行 0 字节 `fs.write`。 |
| **M-06** | 会话删除、HTTP Shell 槽位与文件监听并发<br>[planmode.go](api/contractimpl/planmode.go#L193-L225)<br>[session.go](api/contractimpl/session.go#L201-L255)<br>[shell_http.go](api/contractimpl/shell_http.go#L106-L184)<br>[watch.go](api/contractimpl/watch.go#L53-L112) | 1. `planCommand` 在 `runtimeSettingsMu` 锁外读配置修改后再整块覆盖；`sessionRemove` 未锁子会话 `gate`，且 `forgetSession` 后 `defer release(id)` 又把已删会话的 `gate` channel 重建泄漏进 `r.gates`；<br>2. `sessionShell` 占门禁却无法被 `session.interrupt` 终止，且已退出的进程在 `shells` map 保留 15 分钟占满 64 槽位上限导致新命令全报 409；<br>3. `pollWatches` 未监听 `d.Lifetime.Done()` 泄漏协程，且每 250ms 持互斥锁同步执行最多 512 次 `OpenRoot`+`Stat`；`project.Changes` 对 N 个文件串行派生 `2*N` 个 `git` 进程。 | 加锁前移；级联删除获取子会话 gate 并避免 `release` 重建已忘 ID；`shells` 容量只计运行中进程并接入 `interrupt`；`pollWatches` 监听 `Lifetime.Done()` 并锁外做 I/O；`Changes` 改用单次 `git diff --numstat -z`。 |
| **M-07** | `shell` 工具进程组、内存上限与环境隔离<br>[shell.go](internal/tools/shell/shell.go#L64-L140)<br>[platform.go](internal/tooling/platform.go#L7) | `tooling.AdaptCommand` 为空函数，超时/中止仅杀顶层 `sh -c`，子进程组全部残留；`streamingBuffer` 截断前全量驻留内存可致 OOM；`cmd.Env == nil` 向 Agent Shell 完整暴露服务端所有环境变量密钥，且硬编码 `-c` 不兼容 Windows `cmd.exe`。 | 接入 `DetachProcessGroup` + `TerminateProcessGroup` 与 `CurrentShell().Command`；限制内存缓冲溢写临时文件；过滤敏感环境变量并设 `GIT_TERMINAL_PROMPT=0`。 |
| **M-08** | UTF-8 字节截断、Hashline CRLF 与文件边界<br>[autosave.go](internal/planmode/autosave.go#L20-L47)<br>[classify.go](internal/prewalk/classify.go#L116-L123)<br>[apply.go](internal/hashline/apply.go#L621-L659)<br>[hashline_edit.go](internal/tools/fs/hashline_edit.go#L50-L62)<br>[glob.go](internal/tools/fs/glob.go#L81)<br>[read.go](internal/tools/fs/read.go#L110-L118) | 1. `PlanSaveFileName`（`stem[:32]`）与 `prewalk.clip`（`text[:4000]`）按字节直接截断，≥11 个汉字的中文计划标题 100% 在 UTF-8 字节中间截断产生非法文件名；<br>2. Hashline 编辑未保留 CRLF 换行，Plan Mode 下 `local://` 失配报错暴露宿主机绝对路径诱导模型违规重试，`OpMove` 丢失源文件可执行权限；<br>3. `glob` 先截前 100 条再按 `mtime` 排序且缺 `"--"` 分隔符；`read` 读超大非图片文件无体积上限 OOM；`canvas_show` 未校验 `env.PlanMode` 即落盘写文件。 | 字符串截断按 `[]rune` 或 `utf8.RuneStart` 对齐；Hashline 复用 `detectLineEnding`/`restoreLineEndings` 并在报错中保留逻辑路径；`glob` 补 `"--"` 并排序后截断；`read` 加文件大小上限；`canvas_show` 校验 `PlanMode`。 |
| **M-09** | 上下文估算、LLM 流式与配置校验<br>[context.go](internal/agent/context.go#L104-L120)<br>[openai_stream.go](internal/llm/openai_stream.go#L494-L519)<br>[kimi_transport.go](internal/llm/kimi_transport.go#L165-L171)<br>[kimi_anthropic.go](internal/llm/kimi_anthropic.go#L404-L413)<br>[support.go](internal/config/support.go#L88-L94) | 1. `agent.ContextTokens` 仅取最新 Assistant 的 `Usage.Input` 而漏加其自身的 `Usage.Output`，长输出后严重低估上下文导致漏触发自动压缩；<br>2. `finalizeOpenAIToolBuilders` 假定 `tool_calls[].index` 从 `0` 连续递增，网关从 `1` 起始时静默丢弃工具调用，且 `onChunk == nil` 时 panic；<br>3. Kimi 传输层与流式错误抹除底层错误链与 `error.message`，使重试与 `IsContextOverflow` 压缩恢复失效；<br>4. `internal/config` 的 `validateSubconfigs` 为空函数；Go `sdk/auth/sdk.go:L374` 用 `string(rune(page))` 编码分页参数必报 422。 | `ContextTokens` 加上最新 Assistant 的 `Output`；OpenAI 工具按 map key 排序组装；Kimi 保留网络错误类型与上游错误文本；补齐 `validateSubconfigs` 与 Go SDK `strconv.Itoa`。 |
| **M-10** | 梯队 `#variant` 匹配与模型/供应商字段清空<br>[conversation-options.ts](ui/packages/app/src/composer/conversation-options.ts#L17-L34)<br>[teams.tsx](ui/packages/app/src/settings/teams/teams.tsx#L29-L34)<br>[team-dialog.tsx](ui/packages/app/src/settings/teams/team-dialog.tsx#L128-L135)<br>[params-dialog.tsx](ui/packages/app/src/providers/models/params-dialog.tsx#L109)<br>[add-dialog.tsx](ui/packages/app/src/settings/providers/add-dialog.tsx#L199-L213) | 1. 后端 `team.list` 返回 `provider/model#variant` 后，前端 `conversation-options.ts`、`teams.tsx`、`team-dialog.tsx` 均未拆分 `#variant`，导致选梯队不切模型芯片、设置页匹配不到模型名称与上下文窗口；<br>2. `DialogModelParams` 清空 `reasoning_levels` 时省略字段，`AddProviderDialog` 与后端 `provider.Update` 忽略空字符串，导致已保存的档位、`displayName`、`baseURL`、`defaultModel` 无法清空。 | 抽取 `splitTeamModelRef` 统一剥离 `#variant`；`params-dialog.tsx` 显式传空数组 `reasoning_levels: []`，前后端允许显式清空供应商可选字段。 |
| **M-11** | Plain-HTTP 局域网剪贴板未降级崩溃<br>[open-in-app.tsx](ui/packages/gui-plugins/src/file/open-in-app.tsx#L135)<br>[web.ts](ui/packages/app/src/runtime/platform/web.ts#L8-L53)<br>[render.tsx](ui/packages/app/src/runtime/plugin/render.tsx#L215)<br>[prompts.tsx](ui/packages/app/src/settings/prompts/prompts.tsx#L198) | 在 `http://<LAN-IP>:4007`（非 SecureContext）下 `navigator.clipboard` 为 `undefined`：`useOpenInApp.copyPath`、`render.tsx` 等多处裸调 `navigator.clipboard.writeText(...)` 同步抛出未捕获 `TypeError`，`prompts.tsx` 静默吞错失效（且 `web.ts:L43` 通知图标硬编码外部 `https://opencode.ai/...`）。 | 在 `createWebPlatform` 中接入带 `execCommand("copy")` 回退的 `writeClipboard`，并将所有裸 `navigator.clipboard` 替换为平台/通用剪贴板函数；通知图标改用本地静态路径。 |
| **M-12** | SSE 重连退避、工具渲染与回合测量细节<br>[connection.ts](ui/packages/client/src/solid/connection.ts#L33)<br>[shared-events.ts](ui/packages/client/src/shared-events.ts#L89)<br>[renderer.tsx](ui/packages/gui-plugins/src/goal/renderer.tsx#L76-L81)<br>[tool-renderer.tsx](ui/packages/session-ui/src/tools/tool-renderer.tsx#L169)<br>[session-turn.ts](ui/packages/util/src/session-turn.ts#L36-L82) | 1. `createClientConnection` 固定 1s 重连无指数退避，且 `stop()` 未清理 10ms `flushTimer`；`goal/renderer.tsx` 独立事件流异常退出后不重订；<br>2. `question` 工具渲染器不支持后端合法接受的单对象或 JSON 字符串 `questions`；`shell` 取消匹配大小写不一致且旧时间线折叠态不显示非零退出码/超时；<br>3. `SessionTurn.legacy()` 将新会话首个运行中回合误判为无 `idle` 旧会话，且 >20 步分页截断时 token 分子与耗时分母口径不一致；`@opencode/patchmark` 的 `renderAlt` 存在 `<img alt>` 属性逃逸。 | SSE 重连改为带抖动指数退避并在 `stop()` 清理 `flushTimer`；`question` 兼容单对象/字符串，`shell` 忽略大小写并补退出码徽标；修正 `SessionTurn.legacy()` 首回合判定与分页回退；转义 `patchmark` 的 `alt`。 |
| **M-13** | i18n 双语漏翻（违反根 `AGENTS.md`）<br>[btw/i18n/en.ts](ui/packages/gui-plugins/src/btw/i18n/en.ts)<br>[sources/i18n/en.ts](ui/packages/gui-plugins/src/sources/i18n/en.ts)<br>[file/i18n/zh.ts](ui/packages/gui-plugins/src/file/i18n/zh.ts)<br>[review/i18n/zh.ts](ui/packages/gui-plugins/src/review/i18n/zh.ts) | `gui-plugins` 中 `btw`（10 键，`/` 菜单出现英文）与 `sources`（1 键）缺失整份 `zh.ts`；`file/i18n/zh.ts` 缺 7 键（`tab.activity`、`preview.outside`、`comment.*` 等）；`review/i18n/zh.ts` 缺 5 键（`sidebar.noChanges`、`comment.*` 等）；`app/.../zh.ts` 残留 80 条已删桌面壳的 `desktop.*` 死词条。 | 为 `btw` 与 `sources` 新增并注册 `zh.ts`，补齐 `file` 与 `review` 缺失的 12 条中文词条，清理 `app/.../zh.ts` 中残留的 `desktop.*` 键。 |
| **M-14** | 前端 ESLint 新增 11 处 `error` 级违规<br>[workbench-auth.tsx](ui/packages/app/src/runtime/server/workbench-auth.tsx#L128-L130)<br>[account.tsx](ui/packages/app/src/settings/account.tsx#L365)<br>[editor-dialog.tsx](ui/packages/app/src/settings/mcps/editor-dialog.tsx#L75)<br>[prompts.tsx](ui/packages/app/src/settings/prompts/prompts.tsx#L100)<br>[websearch.tsx](ui/packages/app/src/settings/websearch/websearch.tsx#L30)<br>[tool-renderer.tsx](ui/packages/session-ui/src/tools/tool-renderer.tsx#L1747) | `pnpm run lint` 以退出码 `1` 失败，含 11 处硬错误：`workbench-auth.tsx`（3 处 `FormDataEntryValue` `no-base-to-string`）、`mcps/editor-dialog.tsx`（`v` 为对象时格式化为 `"[object Object]"`）、`account.tsx`（`no-unsafe-assignment`）、`prompts.tsx`（L100/148/184 共 3 处 `no-floating-promises`）、`websearch.tsx`（`"all" \| string` 冗余联合）、`tool-renderer.tsx`（L1747/3170 共 2 处多余类型断言）。 | 逐处修复上述 11 条 ESLint Error，恢复 `0 errors` 基线，并继续推进 `TODO.md #8` 剩余 323 条 `solid/reactivity` 告警收尾。 |
| **M-15** | `ScrollView` 键盘劫持、Skills 面板不刷新与文件面板跨会话串路径<br>[scroll-view.tsx](ui/packages/ui/src/components/scroll-view.tsx#L526-L584)<br>[server-panel.tsx](ui/packages/gui-plugins/src/details/server-panel.tsx#L776-L784)<br>[browser.tsx](ui/packages/gui-plugins/src/file/browser.tsx#L69-L89) | 1. `ScrollView.onKeyDown` 未检查 `e.defaultPrevented` 且未排除 ARIA 复合控件（`role="tab"`/`combobox`/`menu` 等），按方向键或 Home/End 时外层滚动条同步跳动；<br>2. `SessionServerPanel` 要求 `event.location?.directory === props.directory`，但后端 `skill.updated` 事件无 `location` 字段，导致启停技能后列表永不刷新；<br>3. `SessionFileBrowserTab` 的 `uploadFolder` 与 `html` 未随 `session.key` 重置，切换会话后上传文件会串入上一会话的子目录路径。 | `ScrollView` 增加 `if (e.defaultPrevented) return` 与 ARIA 角色排除；`server-panel.tsx` 放行 `!event.location`；`browser.tsx` 在会话/工作区变化时重置 `uploadFolder` 与 `html`。 |
| **M-16** | `HumaRecoverMiddleware` 死代码静默吞没堆栈<br>[middleware.go](api/h/middleware.go#L171-L189) | `HumaRecoverMiddleware` 当前虽未在 `NewAPI` 挂载，但其实现包含空操作 `if opID != "" { _ = opID }` 且完全不记录 `recover()` 值与调用栈；一旦后续有人挂载在 Huma 层，将先于 `gin.Recovery()` 吞掉全部崩溃现场。 | 删除该未使用的残缺函数（统一由 `gin.Recovery()` 处理），或在其中补齐完整的 `zap.Error` + `debug.Stack()` 日志记录。 |

---

## 五、Low（P3）低危与工程卫生问题

1. **CLI 非法参数以退出码 0 退出 & `install.go` 空指针崩溃**：[main.go](main.go#L50-L53) 使用 `flags.ParseArgs(&opts, os.Args)` 并在 `err != nil` 时一律 `return nil`（非法参数仍退出码 `0`）；[install.go](install.go#L42-L67) 在 `service.New` 失败后未 `return` 直接解引用 `s` panic，且残留 `"SealDice将自动随系统启动"` 模板文案。
2. **`.gitignore` 否定规则失效**：[.gitignore](.gitignore#L23-L24) 写了 `data/` 后紧跟 `!data/config.example.yaml`（Git 不遍历已整体忽略的目录，应改为 `data/*`）。
3. **PKCE 空 `method` 默认值与重置邮件 HTML 转义**：[pkce.go](service/oauth_server/pkce.go#L30-L32) 将空 `code_challenge_method` 默认为 `"S256"`（RFC 7636 §4.3 规定默认为 `"plain"`，或应显式拒绝空值）；[smtp.go](service/email/smtp.go#L591) 拼接 `<a href="%s">` 未对 `resetURL` 调用 `html.EscapeString`。
4. **Prewalk 同模型关闭思考被误判为 No-op**：[prewalk.go](internal/prewalk/prewalk.go#L289-L308) 的 `canonicalThinking` 将默认 `""`/`"inherit"` 与 `"off"` 等同，导致默认开启思考的模型无法通过 Prewalk 切换到同模型的 `"off"` 思考档位。
5. **Skills 启停并发无锁与大小写不一致**：[disabled.go](internal/skills/disabled.go#L73-L113) 读写 `skills.disabled` 无互斥锁且未校验换行符；`Find` 忽略大小写而 `Filter`/`Only` 精确匹配大小写。
6. **Goal 评审 JSON 截取与 Windows 根目录右键菜单转义**：[judge.go](internal/goal/judge.go#L26-L40) 首 `{` 截取易被前置说明中的 `{var}` 干扰；[tray_windows.go](internal/servetray/tray_windows.go#L259-L266) 的 `"\"%V\""` 在 `C:\` 根目录展开为 `"C:\"` 触发转义引号错误；[project.go](service/project/project.go#L106) 遍历 `map` 探测 VCS 标记顺序非确定性。
7. **前端 `split()` 潜在同名键遮蔽与基础表单 `aria-invalid` 覆盖**：[call.ts](ui/packages/client/src/heyapi-adapter/call.ts#L94-L102) 未在 `routegen` 阶段校验 `path/query` 与 `body` 同名字段冲突；`propose` 工具缺专用渲染卡片（[tool-renderer.tsx](ui/packages/session-ui/src/tools/tool-renderer.tsx#L1753)）；[text-input.tsx](ui/packages/ui/src/forms/text-input/text-input.tsx#L78) 与 [textarea.tsx](ui/packages/ui/src/forms/textarea/textarea.tsx#L28) 在 `{...inputProps}` 后无条件覆盖外部传入的 `aria-invalid`。
8. **前端 Workspace 依赖双版本分裂与遗留死代码**：[ui/package.json](ui/package.json#L51-L77) 的 `catalog`（`vite@7.3.7`、`tailwindcss@4.1.11`）与 `app`（`vite@8.2.4`、`tailwindcss@4.3.3`）跨主版本分裂；`app/src/usage/{dialog,model,go-meter}.tsx` 与 `account-actions.ts` 仍残留调用已下线接口的孤儿模块。

---

## 六、分阶段修复路线图建议

```mermaid
flowchart LR
    P0["第一批：阻断级安全与核心协议 (P0)"] --> P1B["第二批：后端并发/工具沙箱与事件结算 (P1)"]
    P1B --> P1F["第三批：前端引导/队列/鉴权与渲染修复 (P1)"]
    P1F --> P2["第四批：Docker/DB/i18n 与工程卫生收口 (P2-P3)"]
```

1. **第一批（立即修复 / P0）**：收紧 `noAuth` 回环/同源/`Host` 校验并关闭默认通配 CORS（**C-01**）；修补 `/api/v1/admin/*` 的 `IsAdmin` 鉴权（**C-02**）；校验 `SessionID` 消除 `os.RemoveAll` 穿越（**C-03**）；脱敏 `providerDTO.APIKey` 并明确工作台用户边界（**C-04**）；封堵 `webfetch` `DialContext` 级 SSRF（**C-05**）；修复 Anthropic 并行 `tool_result` 合并与 `ReasoningSignature` 保留（**C-06**）；打通前端 `ProviderTip` 首次引导与 `title-model.ts` 前缀格式（**C-07、C-08**）。
2. **第二批（后端稳定性与沙箱收口 / P1）**：落地 `WorkspaceRoot` / `coddyimport` / `sessionShell` 权限边界（**H-01～H-05**）；修复 `zstd.Decoder` 池与公开接口限流容量（**H-06**）；统一 `contract.wrap` `Normalize()`、4 条回合退出路径 `idle` 边界、子代理 `acquire` 互斥锁与 `prewalk` 锁保护（**H-07～H-10**）；消除 `piagent` / MCP `Pool` / `hooks` / `form` 的并发崩溃、进程泄漏与悬空 `ToolCall` 锁死（**H-11～H-13**）。
3. **第三批（前端体验与状态一致性 / P1）**：修复文件预览 `blob:` 与 `webfetch` XSS（**H-14**）；加固 `queue.ts` 重排 404 恢复、401 退登容器隔离、MCP 文本框草稿状态与迁移页缓存刷新（**H-15～H-18**）；补齐客户端 Huma 状态码匹配、`Sources` JSON 解析及子代理/Hashline 时间线渲染（**H-19、H-20**）。
4. **第四批（构建部署与长效质量门禁 / P2–P3）**：修复 `Dockerfile` 与清理 Git 跟踪的 52MB 二进制（**M-01**），加固静态文件服务与数据库读写分离/索引（**M-02～M-04**），清空 11 条新增 ESLint Error 与 `gui-plugins` 中文漏翻（**M-13、M-14**），最后收口剩余交互与边界项。
