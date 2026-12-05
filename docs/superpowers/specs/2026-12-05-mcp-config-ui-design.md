# 规格：MCP 服务器的配置页面

日期：2026-12-05
状态：待批准
前置：`docs/superpowers/plans/2026-12-05-mcp-support.md`（MCP 已接入，工具可用）

## 1. 意图

**给读者一个真正能配置 MCP 的页面。** 今天 MCP 服务器只能手工编辑 `mcp.json`，页面上只能看不能改：
`settings.extensions.manageConfig` 是一句静态文案，工具栏里没有"添加"，每行没有"编辑/删除"。

用户可见的结果：

- 在 设置 → 项目 → 扩展 → MCPs（以及将来的根级入口）能看到服务器列表，并**新增、编辑、删除**。
- 新增/编辑用一个对话框：传输类型（stdio / http / sse）、命令与参数、环境变量、URL、请求头、禁用的工具。
- 保存后列表立刻反映新状态，不需要重启服务。
- 项目级声明（随 checkout 分发）与全局声明的写入位置不同，且**不会把开关写进仓库**。

## 2. 非目标（明确不做）

- 不做 OAuth / `needs_auth` 的登录流程（`integration` 那套已存在，本次不接）。
- 不做从 Cursor / VSCode / Claude 导入 JSON。
- 不做 MCP 资源（resources）的浏览界面（后端已有目录接口，前端不动）。
- 不改 `internal/piagent`；不改工具适配与执行路径。
- 不做远程传输（`http`/`sse`）的**运行时**验证以外的增强——表单能存、能列、状态能报即可（Task 9 仍未做，远程连接会显示 `failed`，这是预期）。

## 3. 约束

仓库既有规矩，写进规格以免实现时再讨论：

- **契约是权威**：`api/contract` 手写 → `pnpm generate` 三步链路 → `client/src/heyapi*`。新增 op 必须走这条链，不能手改生成文件。
- **列表接口的信封**：`{data: 数组}` 走 `unwrap: false`，前端读 `.data`。
- **判别器靠 Go tag**：状态用已声明的 `McpStatus` 联合体，不新增 `any` 字段。
- **文案**：新增界面文案必须**同时**写 `en.ts` 与 `zh.ts`（根 AGENTS.md 的规矩，覆盖 `ui/packages/app/AGENTS.md` 里"只加英文"的上游约定）。
- **状态机**：对话框的加载/提交/错误走显式状态机（`machine.ts` + 纯 `transition`），与 `skill-switch.ts`、`extension-load-machine.ts` 同级。
- **不加测试专用接缝**：不做 test-only 导出、`now`/`delay` 参数、只给测试用的 `data-*`。

## 4. 侦察结论

### 4.1 现有接缝（要扩展的，不是并行造一个）

| 位置 | 现状 |
|---|---|
| `internal/mcp/config.go` | 读两个 `mcp.json`，合并、展开、门禁；`Declaration` 已是内存模型 |
| `internal/mcp/trust.go` | 指纹 = sha256(type/command/args/env/url/headers)，回执存 `<home>/mcp-trust.json` |
| `api/contract/ops_mcp.go` | 4 个 op：`mcp.list`、`mcp.resource.catalog`、`experimental.mcp.connect/disconnect`（**只读 + 运行时开关**） |
| `api/contractimpl/mcp.go` | 已实现那 4 个 |
| `ui/.../settings/workspaces/project-extensions.tsx` | MCPs 子页：项目级 + 全局两条列表、状态圆点、每行开关；`manageConfig` 是静态文案 |
| `ui/.../providers/connect/mcp.tsx` + `mcp-machine.ts` | 开关控制器（connect/disconnect），失败有 toast；本次复用不动 |
| `internal/skills/disabled.go` | UI 写配置文件的既有先例：临时文件 + rename |

因此这不是从零建页面，而是**补齐写操作 + 给列表加编辑入口**。

### 4.2 coddy-agent 值得移植的（配置面，不含协议实现）

- 行数据模型：`name / source(global|local) / transport / command / args / env / url / headers / enabled / status / error / fingerprint / tools[] / disabledTools`。
- `PUT /{name}` + `DELETE /{name}` + 服务级工具开关，`?fingerprint=` 做乐观并发，冲突返回 **409** 并提示"文件已变，请重新打开"。
- 密钥以 `<redacted>` 往返：读只给名字，写回 `<redacted>` 表示"保留原值"；文件权限 0600。
- 项目级**开关**写到 `<home>` 的 overrides，而不是写进 checkout——仓库文件保持发包时的样子。
- 通过 UI 保存一份项目级声明，即视为对该声明的批准（读者亲手输入就是那个决定）。
- 表单校验规则：名字非空、不含空格与 `/ \`；`command` 或 `url` 至少一个；`args` 是字符串数组；`env`/`headers` 是字符串到字符串。

### 4.3 coddy-agent **不该移植**的

- 写回时丢掉未知键（typed struct 整体 re-marshal）。读者手写在行里的字段会静默消失——本规格要求保留。
- 全局 `0o600` 强改：如果原文件是 0644（共享机器、团队约定的仓库文件），改成 0600 是意外行为。只在**新建**时用 0600。
- 删除无确认、无撤销。
- 让 `mcp-trust.json` 与 `mcp-overrides.json` 各自为政而不复用已有的 `Declaration.Fingerprint()` 语义。

## 5. 三个需要拍板的取舍

### 5.1 契约形状

| 方案 | 取舍 |
|---|---|
| A. 扩展现有 `mcp` 命名空间：`mcp.server.get/set/remove` | 与 `mcp.list` 同族；生成的 TS 是 `api.mcp.server.*`；符合仓库 operationId 派生规则 |
| B. 沿用 coddy 的 `PUT/DELETE /mcp/{name}` 但 operationId 叫 `mcp.set/remove` | 路径更短；但 `mcp` 下会同时挂 `list`/`resource`/`server`，层级不如 A 一致 |
| C. 拆独立 feature `mcpserver` | 会与 `mcp` 抢命名，前端要多一个命名空间 |

**选 A。** 新增三个 op：

```
GET    /api/mcp/server/{server}?location[directory]=   → mcp.server.get
PUT    /api/mcp/server/{server}?location[directory]=   → mcp.server.set
DELETE /api/mcp/server/{server}?location[directory]=&scope= → mcp.server.remove
```

- `get` 返回：`name, scope(local|global), transport, command, args, env(值一律 <redacted>), url, headers(同), disabled, disabledTools, tools[{name,description,enabled}], fingerprint, status, error?`。
- `set` 请求体同形（`env`/`headers` 值为 `<redacted>` 表示保留），外加 `scope` 与可选的 `fingerprint`；响应返回保存后的行。
- `remove` 只接受 `scope`（全局/项目各一份），删掉后返回 204。

`mcp.list` 保持现状不动（它只服务于"有哪些服务器、什么状态"），`get` 才带完整声明——这样列表接口永远不会把 `command`/`args` 带进页面。

### 5.2 写哪个文件

| 方案 | 取舍 |
|---|---|
| A. 一律写 `mcp.json`（含项目级的 `disabled`） | 最简单；但"禁用这个项目服务器"会污染仓库，且下次 `git checkout` 可能被覆盖 |
| B. 声明写 `mcp.json`；**开关**（`disabled`/`disabledTools`）写 `<home>/mcp-overrides.json`（按工作区键） | 仓库文件只承载声明，开关是读者本机偏好；多一个文件与一次合并 |
| C. 开关只做运行时（现状） | 最省；但重启后丢失，读者会认为"关了又自己开了" |

**选 B**，与 coddy 一致。全局服务器的开关直接写 `<home>/mcp.json`（它不属于任何仓库），项目服务器的开关写 overrides。overrides 与回执一样按 `WorkspaceKey(cwd)` 分键。

### 5.3 密钥

**选 `<redacted>` 往返**（与 coddy 一致）：`get` 只给名字与占位符；写回占位符即保留原值；要求"保留"但文件里没有该键时拒绝并提示。文件新建 0600，已存在则保持原权限。

## 6. 采纳的方案（一句话）

在现有 MCPs 子页上补齐写操作：契约加 `mcp.server.get/set/remove`，后端把声明写回各自的 `mcp.json`（保留未知键、项目级开关走 overrides、指纹做乐观并发），前端在 `ProjectSectionHeader` 的动作位放"添加"，每行加"编辑/删除"，编辑用对话框（复用 `skill-dialog.tsx` 的形态与 `project-extensions.tsx` 的行样式），保存后靠已有的 `mcp.status.changed` 事件刷新，无需轮询。

## 7. 验收标准（测试要编码的）

**后端（`internal/mcp` 单测）**

1. 保存一份新声明后，重新 `Load` 能读回同样内容；文件里原有未知键（例如 `"foo": 1`）仍在。
2. 写回 `env` 值为 `<redacted>` 时保留旧值；旧值不存在时返回错误且**不写文件**。
3. `disabled`/`disabledTools` 属于项目级服务器时写入 overrides，`mcp.json` 字节不变。
4. `fingerprint` 与磁盘当前值不符时返回冲突错误，文件不变。
5. 写入是原子的：写失败（目标是目录）后原文件仍可读。
6. 保存项目级声明后，该工作区对该声明的信任回执存在（读者输入即批准）；改一个字符后回执失效。

**后端（`api/contractimpl` 层）**

7. `mcp.server.set` 名字为空 / 含空格 / 含 `/` → 400；`command` 与 `url` 都空 → 400。
8. 指纹冲突 → 409，且响应体含可展示的原因。
9. `mcp.server.get` 的 `env`/`headers` 值一律是 `<redacted>`，绝不出现真实值。
10. 成功的 `set`/`remove` 会发出 `mcp.status.changed`（前端已在监听）。

**前端（类型检查 + 真浏览器）**

11. `pnpm -C ui generate` 后 `tsc --noEmit` 在各包为 0 错误。
12. 设置页 MCPs 子页：点"添加"能填表并保存，列表出现新行且状态正确（stdio 服务器应显示 `pending` 或 `connected`）。
13. 编辑一份已有服务器，改 `args` 后保存，重新打开对话框能看到新值；`env` 值显示为 `••••`/`<redacted>` 而非明文。
14. 删除有确认步骤，确认后行消失，且再次点同一名字的 `connect` 返回 404。
15. 一个无法启动的服务器（例如 `command: "/bin/false"`）保存后行显示 `failed` 与原因，不阻塞页面其余部分。

## 8. Review Focus（测试覆盖不到、最容易出问题的地方）

1. **未知键保留**：读者在 `mcp.json` 里手写的字段被我们的写回抹掉，是这类改动最典型的破坏。测试只覆盖一个示例键，实现要保证是"只改我认识的键"而不是"重建整个对象"。
2. **两个作用域的删除**：同名服务器同时存在于全局与项目时，`remove?scope=` 必须删对文件；删错会让读者的另一份配置消失。
3. **指纹边界**：`disabled`/`disabledTools` 不在指纹内（否则每切一个工具就要重新批准），但 `command`/`args`/`env`/`url`/`headers` 在。任何把开关并入指纹的实现都会让信任闸门变成噪音。
4. **并发写**：两个标签页同时保存同一服务器；指纹只保护"基于陈旧读取的写"，不保护"两次都基于最新读取"。overrides 的写入需要进程内互斥 + 临时文件 rename。
5. **对话框的加载态**：`get` 是异步的，读者可能在返回前点保存。状态机必须让保存按钮在 `loading` 阶段不可用。
6. **`location[directory]` 缺失**：设置页在"根级"没有目录时会退化成服务端默认目录；写操作绝不能因为目录为空就写到 `./mcp.json`。

## 9. 待确认

1. 契约按 §5.1 的 A 方案（`mcp.server.get/set/remove`）加三个 op，可以吗？
2. 项目级开关走 `<home>/mcp-overrides.json`（§5.2 B），还是你更希望"开关只做运行时、不落盘"（C）？
3. 编辑表单要不要包含**逐工具开关**（`disabledTools`）？GoLand 一个服务器就 43 个工具，全部进工具表会明显占用上下文，我倾向要做；但它是本次里最容易被砍的一块。
4. 页面位置：就放在现有的 项目 → 扩展 → MCPs（同时列出全局与项目两级），还是额外需要一个根级 `设置 → MCP` 入口？

批准后我再写计划（`docs/superpowers/plans/2026-12-05-mcp-config-ui.md`），然后逐任务 RED→GREEN。
