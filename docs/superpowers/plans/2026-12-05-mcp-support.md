# 实施计划：MCP 支持

前序分析：本计划的取舍依据见与 coddy-agent / late-cli / opencode 三家实现的对照结论。
参考实现：`/home/pinenut/GolandProjects/opencode`（契约与 UI 的源头）、`/home/pinenut/GolandProjects/late-cli`（官方 SDK 可行性）、`/home/pinenut/GolandProjects/coddy-agent`（安全语义参考，实现不采纳）。

日期：2026-12-05
状态：M1 与 M2 已实施（Task 1→6），Task 7 已完成除"模型主动发起调用"外的验证；Task 8 已包含在实现中（资源目录），Task 9 未做。
执行顺序：M1（Task 1→5，本地 stdio 工具跑通）→ M2（Task 6→7，契约与 UI）→ M3（Task 8，资源）；Task 9 后置且默认不做。

## 实施结果（2026-12-05）

新增 `internal/mcp`（config / trust / phase / catalog / name / stdio / conn / pool / adapter / content / resource / shared），
改 `internal/tools/builtin.go`、`api/contractimpl/{boot,prompt}.go`、`internal/agentconfig/agentconfig.go`，新增 `api/contractimpl/mcp.go`。

用真实服务器（GoLand MCP Server）验证：

- 43 个工具，注册名全部为 `goland_*` 且 ≤64 字符
- `flush` 耗时 1.68s（有界窗口 2s 内）
- 一次真实 `CallTool` 经适配器返回结构化结果
- `GET /api/mcp` → `connected`，`title` 回退到 `serverInfo.name`（GoLand 不发 title）
- connect/disconnect → 204，并在 SSE 上发出 2 条 `mcp.status.changed`

配置位置：`<pinecode home>/mcp.json`，home 由 `agentconfig.Home()` 决定（`PINECODE_HOME` → `CODDY_HOME` → `~/.pinecode`）。


## 基线（改动前，用于区分既有失败）

`go build ./...` 通过。契约层 MCP 已有一半：

- `api/contract/ops_mcp.go` 注册了 4 个 op，`features.go:46` 里 `Enabled: true`
- `api/contractimpl/` 下**没有 mcp.go** → 4 个 op 经 `contract.wrap` 返回响应类型的零值（`GET /api/mcp` 得到 `{"data":[]}`）
- `McpStatus` 判别联合**已完成**（4941e4d「feat(contract): MCP 状态发布为命名联合体」）：
  `schemas.go:1062-1074` 是 `Status McpStatus`，`unions.go` 里有 `namedUnion(r,"McpStatus",Pending,Connected,Disabled,Failed,NeedsAuth)`，
  生成的 `types.gen.ts:808` 也是联合体。**本次不动契约类型。**
- 事件无类型声明但可发：`contract.PublishTypedEvent(eventType string, data map[string]any)`（`hub.go:87`）不校验类型；
  前端 `solid/data.ts:1631,1640` 已在 `switch` 上等 `mcp.resources.changed` / `mcp.status.changed`
- 前端 MCP 界面已存在（`new-session/mcp.ts`、`providers/connect/mcp.tsx`、设置页 `route.ts:29` 的 `mcps` 子页）

工具侧接缝现状：

- `internal/piagent` 是 pi-agent-core 1.8.0 的逐文件移植，`AgentTool` 接口 = `Name/Description/Parameters/ExecutionMode/PrepareArguments/Execute`
- 工具装载每回合一次：`api/contractimpl/prompt.go:214` `loadout := tools.Loadout(toolEnv)`
- pi 的工具表差分已可用：`loop.go:513 toolStateChangesBetween` + `agent.go:344 SetTools`
- `internal/tooling/registry.go:27 RegisterMCPTool` 存在但**无调用者**（继承来的死代码，本次删除或规避）
- 权限兜底已正确：`prompt.go:543` 未知工具名 → `(name, ["*"], ["*"])`

依赖：模块缓存里已有 `github.com/modelcontextprotocol/go-sdk` v1.3.1（要求 go ≥1.23，本项目 go 1.25.0）。
`mcp.CommandTransport{Command: *exec.Cmd}` 负责起子进程；`ClientSession.Tools()` 自带游标分页；
`ClientOptions.ToolListChangedHandler` 提供列表变更通知；`mcp.NewInMemoryTransports()` 用于测试。

## 总览

MCP 以**工具来源**的身份接入，别的什么都不改：

```
~/.pinecode/mcp.json + <cwd>/.pinecode/mcp.json     声明与信任（Task 1）
        ↓
internal/mcp/pool.go   连接池：refcount + 空闲回收（Task 3）
        ↓  Phase 状态机（Task 2）
internal/mcp/adapter.go  实现 piagent.AgentTool（Task 4）
        ↓
tools.Loadout(env)   ← prompt.go:214 之前先 mcp.Flush(ctx, dir)（Task 5）
        ↓
piagent 循环   ← 对它而言 MCP 只是几个多了的工具，不存在（硬约束）
```

三条硬约束（评审时用来否决任何「顺手加个分支」的提议）：

1. `internal/piagent/**` 本次**一行不改**。
2. 工具名在**注册时**组合出来，循环与 provider 层永不解析名字（不出现 coddy 那种 `strings.Index(name,"__")`）。
3. 回合**不得被 MCP 启动阻塞**：`Flush` 有界 2s，超时就用上一轮的工具表继续。

## 关键约定（各任务共享，名字必须一致）

| 概念 | Go 名 | 位置 / JSON |
|---|---|---|
| 服务器声明 | `mcp.ServerConfig` | `mcp.json` 的 `mcpServers` 对象 |
| 连接池 | `mcp.Pool` | `internal/mcp/pool.go` |
| 生命周期相位 | `mcp.Phase` | `internal/mcp/phase.go`，纯函数 |
| 工具适配器 | `mcp.Tool` | `internal/mcp/adapter.go`，实现 `piagent.AgentTool` |
| 回合前收敛 | `mcp.Pool.Flush(ctx, dir)` | 有界 2000ms |
| 工具名 | `<server>_<tool>`，两侧都过 `normalizeName` | 清洗 + ≤64 |
| 信任策略 | `agent.mcp.project_trust` | `ask`(默认) / `allow` / `deny` |
| 空闲回收 | `agent.mcp.idle_timeout_seconds` | 默认 300，0 = 立刻回收 |

命名规则（`normalizeName`）：保留 `[A-Za-z0-9_-]`，其余 → `_`；单下划线连接；
总长 `>64` 时截断到 60 并追加 `_` + 4 位 FNV 十六进制，保证唯一且满足 OpenAI 的 `^[a-zA-Z0-9_-]{1,64}$`。
**这是本次唯一必须与 opencode 逐字对齐的规则**（`opencode/packages/core/src/tool/runtime.ts:347-352`）。

## 任务表

### Task 1 — internal/mcp：声明解析、环境展开、信任闸门

- **行为**：读 `~/.pinecode/mcp.json` 与 `<cwd>/.pinecode/mcp.json`，合并成一张声明表（项目同名覆盖全局）。
  支持 Cursor 兼容形状：`type`/`command`/`args`/`env`/`url`/`headers`/`disabled`/`disabledTools`。
  值里展开 `${VAR}`、`${VAR:-default}`、`$${` 为字面量 `${`、前导 `~`。
  项目声明须有回执才生效：回执 = `sha256(规范化声明)` 存在 `~/.pinecode/mcp-trust.json`，键为工作区。
- **文件**：新增 `internal/mcp/config.go`、`internal/mcp/trust.go`；改 `internal/agentconfig/agentconfig.go`
  （`Config` 加 `MCP MCPConfig`，含 `ProjectTrust string`、`IdleTimeoutSeconds *int`）。
- **不要动 `internal/config/config.schema.json`**：它不是活的。全仓库没有 `go:embed`、没有任何代码读它，
  `config.SchemaURL`（`support.go:162`）只用来往 config.yaml 顶部写一句编辑器 modeline。
  往里加 MCP 段落不会生效，只会让下一个人以为配置受校验。
- **要点**：声明解析与信任判断都是**纯函数**，不建连接、不读时钟；
  缺失/坏 JSON 只影响对应 server，不整体报错；`disabled: true` 直接进 `Disabled` 相位不连；
  声明规范化用 `canonicalJson` 式稳定排序（字段顺序不影响指纹）。
- **测试**：新增 `internal/mcp/config_test.go` 表驱动：两种位置合并、同名覆盖、四类展开、坏 JSON 隔离、
  指纹随「args 加一个空格」变化、`disabledTools` 不参与指纹（它只影响暴露面，不改变可执行内容）。
- **验证**：`go test ./internal/mcp/ -run 'Config|Trust|Expand' -v`
- **依赖**：无。

### Task 2 — internal/mcp：相位状态机

- **行为**：`Phase` 是纯数据类型，`advance(phase, transition) phase` 是纯函数。
  相位：`Starting{started, settled, retained?, retry?}` / `Idle{retained?}` / `Disabled` / `NeedsAuth{error}` / `Failed{error, retained?, retry?}`。
  对外状态由 `statusOf(phase, hasClient)` 导出：`connected` / `pending` / `disabled` / `needs_auth` / `failed`。
- **文件**：新增 `internal/mcp/phase.go`、`internal/mcp/status.go`。
- **要点**：非法组合不可表示——`Disabled` 不带 retained 与 retry，`Idle`/`NeedsAuth` 不带 retry。
  「带 retained 的 Failed」意味着**失败但仍有上次的工具可用**，`statusOf` 必须继续报 `failed`，
  调用方不得把 `failed` 当「没有工具」（这是 opencode 明写的坑）。
- **测试**：`internal/mcp/phase_test.go` 纯函数测试：每个 transition 在每个 phase 上的结果、
  非法组合编译期就写不出来、`failed+retained` 的工具可见性。
- **验证**：`go test ./internal/mcp/ -run 'Phase|Status' -v`
- **依赖**：无（可与 Task 1 并行）。

### Task 3 — internal/mcp：连接与池（先只做 stdio）

- **行为**：按声明起子进程并用官方 SDK 握手；池按 `(dir, server)` 键管理；refcount + 空闲超时；
  `tools/list` 全量分页读取并缓存；服务器中途断开时保留上次工具、下次调用时惰性重连。
- **文件**：新增 `internal/mcp/pool.go`、`internal/mcp/conn.go`、`internal/mcp/stdio.go`。
- **要点**：
  - 用 `mcp.CommandTransport`；**子进程回收照抄自家 `internal/llm/acp_process.go`**（`Setpgid`、
    关 stdin 后 2s 宽限、SIGTERM→2s→SIGKILL、stderr 只留末尾 1KB 用于报错），不另发明一套。
  - 超时三档，与 `McpRemoteConfigEncodedTimeout` 对齐：startup 30s、catalog 30s、execution 用回合 ctx。
  - 并发拨号：每 server 一个 goroutine + 独立 ctx，**一个 server 失败不拖垮其他**（late-cli 在这里串行失败即放弃，别学）。
  - 池不跨工作区共享（`pool` 字段本次忽略），避免引入 opencode 那套 canonical 键与跨 Location 语义。
- **测试**：新增 `internal/mcp/pool_test.go`，用 `mcp.NewInMemoryTransports()` + `mcp.NewServer` 起**进程内假服务器**：
  握手、工具枚举、refcount 归零回收、空闲超时、一个 server 握手失败不影响另一个、断线后惰性重连。
- **验证**：`go test ./internal/mcp/ -run 'Pool|Conn' -v`
- **依赖**：Task 1（声明）、Task 2（相位）。

### Task 4 — internal/mcp：工具适配器（接缝核心）

- **行为**：`mcp.Tool` 实现 `piagent.AgentTool`，把一个 MCP 工具变成一个循环能调的工具。
- **文件**：新增 `internal/mcp/adapter.go`、`internal/mcp/content.go`。
- **要点**：
  - `Name()`：注册时算好的 `<server>_<tool>`（见关键约定的 `normalizeName`）。
  - `Parameters()`：SDK 的 `Tool.InputSchema` 序列化为 `json.RawMessage`；序列化失败或非 object →
    兜底 `{"type":"object","properties":{}}`（照 `internal/tools/adapter.go:38` 的既有做法，让调用能发生并失败得响）。
  - `ExecutionMode()`：`annotations.readOnlyHint || annotations.idempotentHint` → `parallel`；否则 `sequential`。
  - `Execute()`：`CallTool`。`IsError` → 返回 `AgentToolResult{IsError:true}`（**不是** Go error），
    文本为空时兜底 `"MCP tool returned an error"`。
  - 内容分流（照 opencode `tool/mcp.ts:155-186`，且复用我们已有的判断）：`text` 直接内联；
    read 工具认的 MIME 才转成 `piagent.ImageContent` 内联；文本资源内联；
    其余二进制写进会话目录，只回一行「已保存到 X」。
  - 输出限制：适配器**自己**调 `tooling.ApplyOutputLimit`——`Registry.Execute` 那条路我们不经过
    （coddy 正因为漏了这一步，`RegisterMCPTool` 成了死代码、输出限制失效）。
- **测试**：`internal/mcp/adapter_test.go`：`isError` 变错误结果、文本/图片/二进制三条分流、
  超长输出被截断并带提示、`ExecutionMode` 由 annotations 决定、名字清洗与 64 字符截断的边界表。
- **验证**：`go test ./internal/mcp/ -run 'Adapter|Content|Name' -v`
- **依赖**：Task 3。

### Task 5 — 接进 loadout 与有界 flush

- **行为**：回合的工具表里出现 MCP 工具；回合开始前最多等 2s 让正在握手的 server 就位；
  工具列表变更后，下一回合自动换成新表。
- **文件**：改 `internal/tools/builtin.go`（`Loadout` 追加 MCP 工具）；新增 `internal/mcp/flush.go`；
  改 `api/contractimpl/prompt.go:214` 上方插入 `mcp.Flush(ctx, row.Directory)`。
- **要点**：
  - `Flush` 只等「首次启动 / 手动重连」的 server，且只等 2000ms 的剩余额度（opencode `STARTUP_GRACE_MS`）；
    后台重试永远不占步。**这是本任务唯一需要精确复刻的时序语义。**
  - `ToolListChangedHandler` 只做「标记失效」，真正的重建放在下一次 `Flush`，不在回调里做 I/O。
  - 工具表变了不用我们通知模型：pi 的 `toolStateChangesBetween` 会在下次请求前把 `ToolsAdded/ToolsRemoved` 写进 system message。
  - `Loadout` 的签名与返回类型不变（已是 `func(*tooling.Env) []piagent.AgentTool`），MCP 来源通过 `Env` 里的工作目录定位。
- **测试**：`internal/mcp/flush_test.go`：一个永不握手的 server 不拖住回合（断言耗时 <2.5s 且拿到旧表）；
  一个 100ms 握手的 server 的工具出现在同一回合。`internal/tools` 侧加一例断言 loadout 含注入的假 MCP 工具。
- **验证**：`go test ./internal/mcp/ ./internal/tools/ -v`
- **依赖**：Task 4。

### Task 6 — 契约实现：4 个 op + 状态事件

- **行为**：`GET /api/mcp` 返回真实服务器与状态；`GET /api/mcp/resource` 本次先返回空目录；
  `experimental.mcp.connect/disconnect` 做运行时开关；状态变化发 `mcp.status.changed`。
- **文件**：新增 `api/contractimpl/mcp.go`；`api/contractimpl/boot.go` 挂上 handler。
- **要点**：`McpStatus` 的构造用已声明的 `McpStatusConnected/Disabled/Failed/NeedsAuth/Pending` 包成 `McpStatus{Value: ...}`；
  `title` 取握手返回的 `serverInfo.title`；`connect/disconnect` 按 server 名加锁串行，避免并发抖动；
  **不改 `api/contract/**`**——契约已经够用。
- **测试**：`api/contractimpl/mcp_test.go`：列表形状（含 `needs_auth` 分支）、未知 server 的 404、开关后状态翻转。
- **验证**：`go test ./api/contractimpl/ -run 'Mcp' -v` + `curl -s localhost:4007/api/mcp`
- **依赖**：Task 3、Task 5。

### Task 7 — UI 接通与真浏览器验证

- **行为**：设置页 `mcps` 子页列出服务器、能开关；新会话里已挂的 server 工具可见。
- **文件**：本次预期**不动 UI 代码**（界面已存在），只在契约有改动时跑生成链路。
- **要点**：先确认 `new-session/mcp.ts` 读的 `server.status.status` 与我们返回一致；
  若需重生成：`zsh -lic 'cd ui && pnpm generate'`（三步链路见 AGENTS.md）。
- **验证**：真浏览器依次检查——设置页列出 server、切换开关后状态变化、`/api/mcp` 与页面一致；
  控制台无未捕获异常。不接受只看构建通过。
- **依赖**：Task 6。

### Task 8 — 资源目录

- **行为**：`GET /api/mcp/resource` 返回 `resources` 与 `templates`；列表变化发 `mcp.resources.changed`。
- **文件**：改 `api/contractimpl/mcp.go`；新增 `internal/mcp/resource.go`。
- **要点**：`resources/list` 与 `resources/templates/list` 并行读，**容忍只实现前者的服务器**；
  单个 server 失败降级为空目录而不是整体失败；`server` 字段由目录聚合时打上。
  本次不做 `resources/subscribe`，刷新靠 `ResourceListChangedHandler` 事件。
- **测试**：`internal/mcp/resource_test.go`：模板缺失时降级、一个 server 报错不影响其他、`server` 字段正确。
- **验证**：`go test ./internal/mcp/ -run 'Resource' -v`
- **依赖**：Task 6。

### Task 9 — 远程 HTTP 传输（后置，默认不做）

- **行为**：`url` 型 server 通过 Streamable HTTP 连接，失败回退旧版 SSE。
- **要点**：只做 `headers` 静态鉴权，**明确不做 OAuth**（`McpOAuthConfigEncoded` 字段留空即可，不动契约）。
  回退链必须把两次失败分开报，不能拼成一段字符串（coddy 的坑）。
- **依赖**：Task 3。未批准前不排期。

## 验收（M1 就必须满足）

1. 在 `~/.pinecode/mcp.json` 放一个本地 stdio server，重启后端，`curl /api/mcp` 返回 `connected`。
2. 开一个会话，让模型调用它的一个工具：
   抓 SSE 必须看到 `step.started → tool.* → tool result → step.ended → execution.succeeded`，
   且工具名形如 `myserver_read_file`（**没有** `__`，长度 ≤64）。
3. 服务器进程在会话结束后按 `idle_timeout_seconds` 被回收，`ps` 里没有残留（进程组整个退出）。
4. 一个永不握手的 server 不阻塞会话开始：回合照常启动，只是没有它的工具。
5. `go build ./...` 通过；`gofmt -w` 已跑；`go test ./internal/mcp/... ./internal/tools/... ./api/contractimpl/...` 通过。

## 不做的事（避免范围蔓延）

- **不改 `internal/piagent/**`**；不改 `api/contract/**`（`McpStatus` 已就位）。
- **OAuth**、**Code Mode**（契约里的 `codemode` 字段当不存在）、**pool 跨工作区共享**、
  `resources/subscribe`、**sampling / logging / elicitation / prompts**。
- 不恢复 `tooling.Registry.RegisterMCPTool`：MCP 工具不进那个 Registry，直接作为 `AgentTool` 注入 loadout。
  该函数连同注释一并删除，避免下一个人照着它接出第二条路径。

## 已知风险

| 风险 | 应对 |
|---|---|
| 工具名超 64 或与原生工具重名 | `normalizeName` 截断 + 哈希；注入前对全表查重，冲突时加数字后缀并记日志 |
| provider 拒收复杂 schema（`$ref`/`anyOf`） | `Parameters()` 只透传；kimi 那条已有 `kimiChatNormalizeSchema` 兜底，先观察真实报错再决定是否通用化 |
| 子进程泄漏 | 复用 ACP 的进程组回收；Task 3 测试里断言进程确实退出 |
| `idle_timeout` 回收与进行中的工具调用打架 | 池的回收前检查 refcount 与在飞请求数，非零则顺延 |
