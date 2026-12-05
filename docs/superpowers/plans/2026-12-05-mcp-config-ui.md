# 实施计划：MCP 服务器的配置页面

Spec：`docs/superpowers/specs/2026-12-05-mcp-config-ui-design.md`
日期：2026-12-05
状态：待批准
执行顺序：Task 1（契约）→ 2（写路径）→ 3（handler）→ 4（生成客户端）→ 5（编辑器）→ 6（接进列表页）→ 7（真机验收）

已定取舍（来自 spec 的第 9 节，已确认）：

- 契约：`mcp.server.get` / `mcp.server.set` / `mcp.server.remove`
- 开关：声明写各自 `mcp.json`；`disabled` 与 `disabledTools` 以及信任回执存 **SQLite**
- 逐工具开关：**要做**
- 页面：就地改 项目 → 扩展 → MCPs，不新增根级入口

## 基线（改动前，用于区分既有失败）

- `go build ./...` 通过；`go test ./internal/mcp/ ./internal/tools/` 全绿
- `go test ./api/contractimpl/` 有一条既有失败 `TestSessionMessageListProjectsTheLog`（boot_test.go:488），非本次引入，全量回归时按既有失败记录
- 前端类型检查基线在 Task 4 首次改动前先跑一次并存档（各包 `./node_modules/.bin/tsc --noEmit`），避免把既有错误算到本次头上

## 总览

```
Task 1  契约：3 个 op + 类型（api/contract/ops_mcp.go, schemas.go）
   ↓
Task 2  写路径：mcp.json 保守写回 + 指纹冲突 + 状态进 SQLite（internal/mcp/manage.go, store.go；model/mcp_*.go）
   ↓
Task 3  handler：3 个 op + mcp.status.changed（api/contractimpl/mcp.go）
   ↓
Task 4  pnpm generate（三步链路）
   ↓
Task 5  编辑器：状态机 + 对话框（ui/.../settings/mcps/）
   ↓
Task 6  接进列表页：添加/编辑/删除 + 文案（project-extensions.tsx, en.ts, zh.ts）
   ↓
Task 7  真机验收
```

## 关键约定（各任务共享，名字必须一致）

| 概念 | Go 名 | JSON / TS |
|---|---|---|
| 作用域 | `McpScope`（枚举 `project` / `global`） | `scope` |
| 服务器详情 | `McpServerDetail` | 见下 |
| 工具行 | `McpToolInfo` | `{name, description?, enabled}` |
| 密钥占位符 | `Redacted` = `"<redacted>"` | 同字面量 |
| 状态表 | `Store`（`internal/mcp/store.go`）+ GORM 实现 | `mcp_server_state(workspace_id, server, disabled, disabled_tools)`、`mcp_trust(workspace_id, server, fingerprint)` |
| 冲突错误 | `ErrDeclarationChanged` | HTTP 409 |

`McpServerDetail` 字段（`mcp.server.get` 与 `set` 响应同形）：

```
name string
scope "project" | "global"
transport "stdio" | "http" | "sse"
command string
args []string
environment map[string]string   // 值一律 Redacted
url string
headers map[string]string       // 值一律 Redacted
disabled bool
disabledTools []string
tools []McpToolInfo             // 来自已连接/缓存的目录；未连接时为空
fingerprint string
status McpStatus
error *string
```

`set` 请求体 = 上面去掉 `tools`/`status`/`error`/`fingerprint`，加上 `scope` 与可选 `fingerprint`。

**不要用 `local` 表示项目作用域**：契约里的 `type: "local"` 已经表示 stdio 传输，两者混用会让名字有两种含义。

## 任务表

### Task 1 — 契约：三个 op 与它们的类型

- **行为**：注册 `mcp.server.get`（`GET /api/mcp/server/{server}`）、`mcp.server.set`（`PUT /api/mcp/server/{server}`）、`mcp.server.remove`（`DELETE /api/mcp/server/{server}`）；请求都带 `location[directory]`，`set`/`remove` 带 `scope`。类型按上面的约定表声明，`scope` 与 `transport` 用 `enum:"..."` 标签出字面量联合。
- **文件**：改 `api/contract/ops_mcp.go`（三个 op + 请求/响应类型），改 `api/contract/schemas.go`（`McpScope`、`McpServerDetail`、`McpToolInfo`、`McpServerSetBody`）；`features.go` 里 `mcp` 的 op 计数注释从 4 改为 7。
- **要点**：`remove` 返回空的 204 响应类型（与 `experimental.mcp.connect` 同写法）；`set` 走 `PUT` 所以响应体是保存后的 `McpServerDetail`；`McpServerDetail.Environment/Headers` 用 `map[string]string`，不要引入 `any`。
- **测试**：契约包没有单测，本任务的验证是编译 + OpenAPI 输出。
- **验证**：`go build ./...`；`go run . --dump-openapi` 后 `git diff --stat ui/openapi.huma.json` 显示新增三条路径与若干 schema。
- **依赖**：无。

### Task 2 — 写路径：声明进 `mcp.json`，状态进 SQLite

- **行为**：读一份声明（`get` 的数据源）、保存一份声明（新建或替换）、删除一份声明；读一份声明的有效开关。保存时保留未知键、`<redacted>` 往返、指纹冲突返回 `ErrDeclarationChanged`；项目级声明保存即写入信任回执；`disabled`/`disabledTools` 与回执存 SQLite，不写 checkout。
- **文件**：
  - 新增 `internal/mcp/manage.go`（`Read(name)` / `Save(declaration, scope, fingerprint)` / `Delete(name, scope)`）。
  - 新增 `internal/mcp/store.go`：`Store` 接口（`Approved/Servers/ServerState/SetServerDisabled/SetToolDisabled/Approve`），`internal/mcp` 只依赖接口。
  - 新增 `model/mcp.go`：`MCPServerStateModel`（`workspace_id, server, disabled, disabled_tools`）与 `MCPTrustModel`（`workspace_id, server, fingerprint`），注册进 `autoMigrate`。
  - 新增 `model/mcp_store.go`：用 GORM 实现 `mcp.Store`。
  - 改 `internal/mcp/config.go`（`Load` 接受已解析的开关与回执，不再自己读 JSON 状态文件）。
  - 删 `internal/mcp/trust.go` 的文件实现（回执改走 SQLite）；`Fingerprint()` 保留不动。
- **要点**：
  - **未知键保留**：按 `map[string]json.RawMessage` 读整个 `mcpServers` 对象，只重写本次涉及的键，其余原样写回；不要 typed struct 整体 re-marshal。
  - 原子写：临时文件 + `Sync` + `Rename`（照 `internal/skills/disabled.go`）；新建文件 0600，已存在的保持原权限。
  - `<redacted>` 往返：值等于 `Redacted` 时取磁盘当前值；磁盘没有该键则报错且**不写**。
  - 指纹冲突：`set` 带 `fingerprint` 且与磁盘现值不符 → `ErrDeclarationChanged`，文件不动；未带指纹视为"新建/覆盖"。
  - 项目级保存成功 → `Store.Approve(WorkspaceKey(cwd), name, 新指纹)`。
  - 表按工作区键索引，与 `permission_saved` 同一套作用域语义；唯一键 (workspace_id, server)。
- **测试**：`internal/mcp/manage_test.go` 覆盖 spec 验收 1、2、4、5（未知键、`<redacted>` 往返与"没有原值"的拒绝、指纹冲突不改文件、写失败后原文件仍可读）；`model/mcp_store_test.go` 覆盖 2、3、6（开关落库且 `mcp.json` 字节不变、回执存在、改字符即失效）。
- **验证**：`go test ./internal/mcp/ ./model/ -run 'TestManage|TestStore|TestRedacted|TestFingerprintConflict' -v`
- **依赖**：无（与 Task 1 并行）。

### Task 3 — handler：三个 op 与事件

- **行为**：`mcp.server.get/set/remove` 落到 Task 2 的实现；成功改动后发 `mcp.status.changed`；错误按语义映射状态码。
- **文件**：改 `api/contractimpl/mcp.go`；改 `api/contractimpl/boot.go`（三条 dispatch）。
- **要点**：
  - 校验：名字空 / 含空格 / 含 `/ \` → 400；`command` 与 `url` 都空 → 400；未知 `scope` → 400。
  - `ErrDeclarationChanged` → 409，消息可展示（含"文件已变，请重新打开"的意思）。
  - 不存在的服务器 `get`/`remove` → 404。
  - `get` 的 `environment`/`headers` 值一律 `Redacted`；`tools` 取该服务器当前目录缓存（未连接则为空数组，不是 null）。
- **测试**：`api/contractimpl/mcp_test.go` 增补，覆盖 spec 验收 7–10。
- **验证**：`go test ./api/contractimpl/ -run 'TestMcpServer' -v`
- **依赖**：Task 1、Task 2。

### Task 4 — 生成客户端

- **行为**：三步链路重生成，前端拿到 `api.mcp.server.*`。
- **文件**：`ui/openapi.huma.json`、`ui/packages/client/src/heyapi/{types.gen.ts,sdk.gen.ts}`、`ui/packages/client/src/heyapi-adapter/routes.gen.ts`（全部由命令生成，不手改）。
- **要点**：必须用 zsh（`bash -c 'node -v'` 是 v18，rolldown 会炸）。
- **测试**：无新测试；本任务产出类型。
- **验证**：`zsh -lic 'cd ui && pnpm generate'`；`zsh -lic 'cd ui/packages/client && ./node_modules/.bin/tsc --noEmit'` 为 0 错误；`grep "mcp.server" ui/packages/client/src/heyapi-adapter/routes.gen.ts` 有三条。
- **依赖**：Task 1。

### Task 5 — 编辑器：状态机与对话框

- **行为**：一个对话框能加载一份声明、编辑、提交、展示错误；新增与编辑共用；传输类型切换时显示对应字段；逐工具开关来自 `get` 返回的 `tools`。
- **文件**：新增 `ui/packages/app/src/settings/mcps/editor-machine.ts`（纯 `transition` + 状态联合）、`editor-machine.test.ts`、`editor-dialog.tsx`、`editor.css`（若需）。
- **要点**：
  - 状态：`closed` / `loading{attempt}` / `ready{attempt, draft, dirty}` / `saving{attempt}` / `failed{attempt, message, phase}` / `done`。`loading`/`saving` 时保存按钮不可用，`failed` 保留输入。
  - 校验在提交前做（与后端同规则），错误就地显示。
  - `environment`/`headers` 以键值对行编辑；值显示为 `••••` 并标注"保留原值"，未修改则提交 `Redacted`。
  - 传输切换不改用户已填的其它字段值，只切换显示。
  - 不复用 cog 之外的东西：**不新增测试专用接缝**，状态机测试走纯函数。
- **测试**：`editor-machine.test.ts`：加载→就绪、加载中不可保存、提交失败保留输入、指纹冲突进入 `failed` 且提示重开、`loading` 晚到不覆盖新目标。
- **验证**：`zsh -lic 'cd ui/packages/app && ./node_modules/.bin/tsc --noEmit'` 为 0；`zsh -lic 'cd ui/packages/app && ./node_modules/.bin/bun test src/settings/mcps/'`（或仓库既有测试命令）通过。
- **依赖**：Task 4。

### Task 6 — 接进现有 MCPs 子页

- **行为**：`ProjectSectionHeader` 的动作位从静态 `manageConfig` 文案改成"添加"按钮；每个 MCP 行有编辑与删除；删除有确认；保存后列表刷新。
- **文件**：改 `ui/packages/app/src/settings/workspaces/project-extensions.tsx`；新增 `ui/packages/app/src/settings/mcps/row-actions.tsx`（若行内按钮独立成件更清楚）；改 `ui/packages/app/src/runtime/i18n/{en,zh}.ts`（**两边都写**）。
- **要点**：复用既有 `ExtensionRow`/`ExtensionCard`/`SettingsList` 与状态圆点，不自造样式；删除用既有对话框组件做确认；保存成功后不轮询，靠已监听的 `mcp.status.changed` 让 `data.location.mcp.server` 重取（`project-extensions.tsx` 里已有 sync 逻辑）。
- **测试**：不新增单测（repo 规矩：e2e 能证的不写单测）；本任务靠 Task 7 验收。
- **验证**：`tsc --noEmit` 为 0；真浏览器按 Task 7 清单走一遍。
- **依赖**：Task 5。

### Task 7 — 真机验收

- **行为**：无代码；按 spec 验收 12–15 逐条走。
- **验证清单**：
  1. 添加一个 stdio 服务器（用真实的 GoLand MCP），保存后行出现、状态 `connected`。
  2. 打开编辑，改 `args`，保存，重开对话框看到新值；`environment` 值不是明文。
  3. 删除有确认；确认后行消失；对该名字再 `connect` 返回 404。
  4. 添加一个 `command: "/bin/false"` 的服务器，行显示 `failed` 与原因，页面其余部分正常。
  5. 全局与项目各建一个同名服务器，分别删除，确认删的是对应文件。
- **依赖**：Task 6。

## Review Focus（测试覆盖不到、最容易出问题的地方）

按危害排序：

1. **未知键被抹掉**：读者手写在 `mcp.json` 行里的字段静默消失。测试只覆盖一个示例键，实现必须"只改认识的键"。
2. **删错作用域**：同名服务器同时存在于全局与项目时，`remove?scope=` 删错文件，读者的另一份配置消失。
3. **指纹语义漂移**：`disabled`/`disabledTools` 必须留在指纹之外，否则每切一个工具就要重新批准；而 `command/args/environment/url/headers` 必须在里面。
4. **并发写**：两个标签页同时保存。指纹只防"基于陈旧读取的写"；`mcp.json` 的写入仍需临时文件 + rename（DB 侧由事务负责）。
5. **`location[directory]` 为空**：绝不能在目录为空时写到 `./mcp.json`。
6. **对话框加载竞态**：`get` 未返回就点保存；状态机要在 `loading` 阶段挡住。
7. **`tools` 为 null**：未连接时返回 `[]` 而不是 `null`，否则前端 `.map` 会炸。

## 验收（全部满足才算完成）

- `go build ./...` 通过；`gofmt -w` 已跑
- `go test ./internal/mcp/ ./internal/tools/ ./api/contractimpl/` 除既有 `TestSessionMessageListProjectsTheLog` 外全绿
- `pnpm generate` 后 `client` 包 `tsc --noEmit` 为 0
- `ui/packages/app` `tsc --noEmit` 不比基线更差（目标为 0）
- Task 7 的五条真机清单逐条通过，并把结果写进 spec 的"实施结果"
- 文案 `en.ts` 与 `zh.ts` 同时具备

---

## 实施结果（进行中，Task 1–4 完成）

已落地并按真机验证：

| 任务 | 状态 | 证据 |
|---|---|---|
| Task 1 契约 | 完成 | `--dump-openapi` 输出 `mcp.server.get/set/remove` 三条 operationId 与 16 个 Mcp schema |
| Task 2 写路径 | 完成 | `go test ./internal/mcp/ ./model/` 全绿；`manage_test.go` 11 例 + `mcp_store_test.go` 5 例 |
| Task 3 handler | 完成 | `go test ./api/contractimpl/ -run TestMcpServer` 全绿（7 例） |
| Task 4 生成 | 完成 | 119 条路由，`scope: 'project' \| 'global'` 与 `transport` 均为字面量联合 |
| Task 5 编辑器 | 进行中 | 子代理在独立文件 `ui/packages/app/src/settings/mcps/` 内实现 |
| Task 6 接线 | 未开始 | 依赖 Task 5 |
| Task 7 真机 | 后端部分已完成 | 见下方 curl 证据 |

### 实施中发现的偏差（都已按实际修正确）

1. **`mcp.server.remove` 实际返回 204**，不是计划里写的"200 + 空体"：huma 对空响应结构就是这么回答的。契约注释已改。
2. **`mcp.server.get` 不吃 `scope`**：列表行不带作用域，前端无法传。改由后端解析——项目级优先于全局（与 `Load` 的合并规则一致），解析结果放进 `detail.Scope`。`set`/`remove` 仍然强制要求 `scope`，因为写入必须明确落到哪个文件。
3. **`McpServerSetBody` 的传输相关字段改为可选**（`command`/`url`/`args`/`environment`/`headers`）：否则保存一个 stdio 服务器会被 huma 以 422 拒绝，理由是"缺少 url"。
4. **`get` 不存在的服务器 → 404，`remove` 不存在的 → 404，指纹冲突 → 409**，均已用 `huma.ErrorModel.Status` 断言。

### 后端真机验证（curl，服务 pid 1285940）

```
PUT  /api/mcp/server/probe?scope=global          → 200，返回 detail（env 为 <redacted>，fingerprint 有值）
磁盘 mcp.json                                     → TOKEN 真值仍在（s3cret），API 侧只见占位符
顶层 $schema 与 goland.futureField                 → 保存后仍在（未知键保留成立）
GET  /api/mcp/server/probe                        → disabledTools: ["write_file"]（来自 SQLite，非文件）
GET  /api/mcp                                     → goland、probe 两行
DELETE /api/mcp/server/probe?scope=global         → 204
GET  /api/mcp/server/probe                        → 404
```

### 新增的接口（计划外，但是必要的）

- `mcp.NewPool(log, home, trust, idle, store)`：让拥有状态的调用方（启动代码、测试）显式建池。
- `Deps.MCP *mcp.Pool`：dispatcher 可注入池，缺省用进程级单例。
- `Pool.Read/Save/Delete/Invalidate`：编辑入口；保存或删除后作废缓存条目，否则旧命令与其工具会被继续服务。
- `mcp.SetStore(...)` 在 `main.go` 的 `model.DBInit` 之后接线。

### 状态表

`mcp_server_state(workspace_id, server, disabled, disabled_tools, time_updated)` 与
`mcp_trust(workspace_id, server, fingerprint, time_created)`，复合主键，随 `autoMigrate` 建立。
`internal/mcp/trust.go` 里基于文件的回执实现已删除，只保留指纹与 `WorkspaceKey`。

### 前端类型检查基线（本次改动之后测量）

`zsh -lic 'cd ui/packages/app && ./node_modules/.bin/tsc --noEmit'` → **177 个 `error TS`**。
逐文件核对后确认**没有一条由本次改动引入**：

- 我改动的 UI 文件只有生成产物（`ui/openapi.huma.json`、`heyapi/{sdk,types}.gen.ts`、`heyapi-adapter/routes.gen.ts`），
  `git status` 证实 `src/` 下一个文件都没动。
- 唯一 6 条含 "mcp" 的错误在 `src/providers/connect/mcp-sign-in.tsx:36` 与 `src/providers/connect/mcp.tsx:255`，
  报的是 `integration.oauth.connect` 响应里的 `time.expires` 为 `unknown`，属于既有的 integration 类型缺口，
  与本次新增的 `mcp.server.*` 无关。
- 其余 171 条集中在 `src/composer`、`src/session`、`src/runtime/server`（与本特性无关的既有批次）。

结论：本次前端改动新增类型错误 **0**。全量清零是 `2026-12-05-ui-typecheck-recovery.md` 那份计划的活，不在本次范围。

### Task 3 补充用例

`TestMcpServerSetApprovesAProjectDeclaration`：保存一份项目级声明即写入信任回执；改 `command` 后回执指纹变化，
证明"编辑即撤销旧批准"。这与 `internal/mcp` 里的 store 级用例一起，把项目作用域的信任闭环钉在两层上。

### 全量回归（Task 1–3 之后）

`PATH=/usr/local/go/bin:$PATH go test ./...` → 21 个包 `ok`。

`go test ./api/contractimpl/` **exit 1**，唯一失败项仍是既有基线里记录的
`TestSessionMessageListProjectsTheLog`（boot_test.go:488，工具结果未合并），非本次引入。
本次新增的 `TestMcpServer*` 七例 + `TestMcpStatus*` / `TestMcpList*` / `TestMcpTool*` 全部通过。

### Task 7 真机浏览器验证（CDP，headless Chromium 149）

路径：设置 → 项目（A11_PLATFORM_WEB）→ 扩展 → MCP。

已验证：

- 页面渲染，**控制台零错误**、无未捕获异常。
- 页头动作是「添加服务器」按钮（不是原来的静态文案）。
- 点击后对话框打开，文案为「添加 MCP 服务器 / 连接一个为 agent 提供工具的服务器」，
  含名称输入、配置文件输入、args 文本域与开关控件。

未解的一条（**不属于本次引入**，但值得记）：

- 该子页的服务器列表在 headless 会话里渲染为空（显示「尚无 MCP」），
  而同一时刻 `curl /api/mcp` 对同一目录返回 `goland`。
  最可能的原因是 `project-extensions.tsx` 的同步 effect 有
  `if (serverSDK.connection.status() !== "connected") return` 这个守卫，
  无头浏览器里 SSE 未建立时不发同步请求，于是两个列表都空。
  这条路径的代码本次没改过（我只在行内加了按钮），需要一次带活动连接的
  端到端复核才能定性——如实记为未完成项，不当成已通过。

## 复核轮：把"未解项"查到底

### 1. 列表为空的真正原因（是我的 bug，已修）

`locationResource`（`ui/packages/client/src/solid/data.ts:1693`）把响应**按响应自报的 location** 存进缓存，
`list(ref)` 再按请求的 directory 去查：

```ts
sync: async () => {
  const response = await load(locationQuery(location))
  const key = locationKey(response.location)   // ← 用响应里的 location
  publish(key, response.data)
  if (options?.alias && key !== id) publish(id, response.data)   // mcpServer 没开 alias
}
```

而 `mcpList` / `mcpResourceCatalog` 从来没填 `Location`（返回 `{directory: ""}`）。于是每一行都写进了空 key 的槽，
按目录查询永远 MISS，页面恒显示"尚无 MCP"——**与后端数据无关**。`skillList` 是填了的，所以技能页正常。

修法：两个响应都补 `Location`。回归测试 `TestMcpListNamesTheDirectoryItAnsweredFor`，
并做了 RED 验证（临时 stash 掉修复 → 报 `location.directory = "", want "/tmp/..."` → 恢复后通过）。

### 2. 一个把我带偏的环境陷阱（不是代码问题）

修完 `location` 后浏览器里仍为空。原因是 **Vite 一直在服务重新生成之前的旧模块**：

```
源文件 routes.gen.ts 30494 字节，含 6 处 mcp.server
Vite 返回              71399 字节，含 0 处
```

`touch` 不足以让它失效；清掉 `node_modules/.vite` 并重启 Vite 后恢复正常（返回含 3 处 `mcp.server`）。
在旧模块下 `api.mcp.server` 是 `undefined`，编辑对话框的 `load` 效果一调用就抛 TypeError（被 Solid 吞掉），
表现正是"卡在正在加载服务器…、没有请求、没有可见报错"。

教训：**重新生成客户端后必须重启/清缓存**，否则类型检查全过而运行时缺 API。

### 3. 真浏览器走通编辑与删除

同一会话内：

- 编辑：点行内「编辑」→ 对话框加载出 `name=probe-ui, command=run, args=--a` → 改成 `--b` → 「保存」→
  对话框关闭、无错误；`curl` 与磁盘均为 `--b`，`goland` 未受影响。
- 删除：点行内「删除」→ 出现确认框（标题、说明、取消/删除）→ 确认 →
  `probeGone: true`、`golandStill: true`；`DELETE` 返回 204，随后 `GET` 返回 404，磁盘只剩 `goland`。
- 列表：展开「与所有项目共享」后行可见，`goland` 与临时服务器并排显示，各带「编辑」「删除」。

### 4. 删除确认暴露的第二个 bug（已修）

确认标题渲染成了字面量 `删除 {name}？`——仓库的插值语法是 **`{{name}}` 双花括号**，我写的单花括号不会被替换。
（第一次批量替换时把既有键的 `{{name}}` 误改成 `{{{name}}}`，`git diff` 立刻发现并整体回退，随后按 key 名精确修了 4 个键。）

新增 `ui/packages/app/src/settings/mcps/i18n.test.ts` 钉住约定，并做了 RED 验证（改回单花括号 → 1 pass / 1 fail）。

### 5. 既有失败的证明

- 完整跑（不带 `-run`）：`go test ./api/contractimpl/` → exit 1，唯一失败 `TestSessionMessageListProjectsTheLog`
  （`boot_test.go:488: tool state = ... want the merged tool result`）。
- `git log 00b62e0..HEAD -- api/contractimpl/message.go` 为空：我的提交没碰过该文件。
- 在**我动手之前**的提交 `00b62e0` 建 worktree 跑同一条：`--- FAIL: TestSessionMessageListProjectsTheLog (0.89s)`，
  消息逐字相同。结论：既有基线，非本次引入。

### 5.1 既有失败的实测记录（可复核）

以下三段是原样输出，不是转述。

**A. 我的提交没有碰过该测试的实现文件**

```
$ git log --oneline 00b62e0..HEAD -- api/contractimpl/message.go
（空）
```

**B. 当前 HEAD 上跑该测试**

```
$ go test ./api/contractimpl/ -run 'TestSessionMessageListProjectsTheLog'
exit=1
--- FAIL: TestSessionMessageListProjectsTheLog (0.94s)
    boot_test.go:488: tool state = map[content:[map[text:file.txt type:text]] input:map[cmd:ls] status:completed], want the merged tool result
FAIL	auth/api/contractimpl	0.960s
```

**C. 在我动手之前的提交 `00b62e0` 上跑同一条**（该 worktree 里 `internal/mcp/manage.go` 不存在，
即早于本次全部 MCP 改动）

```
$ git worktree add /tmp/pc-baseline-check 00b62e0
HEAD 现在位于 00b62e0 fix(build): 让干净 clone 能够构建
$ ls internal/mcp/manage.go
ls: 无法访问 'internal/mcp/manage.go': 没有那个文件或目录
$ go test ./api/contractimpl/ -run 'TestSessionMessageListProjectsTheLog'
exit=1
--- FAIL: TestSessionMessageListProjectsTheLog (0.97s)
    boot_test.go:488: tool state = map[content:[map[text:file.txt type:text]] input:map[cmd:ls] status:completed], want the merged tool result
FAIL	auth/api/contractimpl	0.995s
```

**B 与 C 的错误行 `diff` 结果为 `IDENTICAL`。** 结论：该失败早于本次改动，属既有基线。
