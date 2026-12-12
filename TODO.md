# TODO

待办事项与未实现项评估。开工前先读 `AGENTS.md`（构建命令、契约生成链路与代码规范）。

---

## 1. `permission.saved` 撤销入口与管理界面

- **优先级**：高（建议优先实现）
- **预估工作量**：小（0.5–1 天，前后端改动路径清晰）
- **现状**
  - 契约层仅有读取：`permission.saved.list`（`api/contract/ops_permission.go`）
  - 后端实现仅有 `permissionSavedList`（`api/contractimpl/permission.go`），前端 store 已拉取到 `store.project.permission[projectID]`（`ui/packages/client/src/solid/data.ts`）
  - 用户点「始终允许」后记录写入 `permission_saved` 表，但没有任何删除接口或设置页入口，误授权后只能直接改数据库恢复
- **要做**
  1. 在 `api/contract/ops_permission.go` 新增 `permission.saved.remove`（如 `DELETE /api/permission/saved/{id}`），按现有 Huma 契约规范定义
  2. 在 `api/contractimpl/permission.go` 实现删除 handler（按 `id` 删除对应行，无需额外 SSE 事件，前端刷新列表即可）
  3. 运行 `pnpm -C ui generate` 同步 OpenAPI、heyapi SDK 与 `routes.gen.ts`
  4. 在 `ui/packages/app/src/settings/` 增加「已保存权限」列表与撤销按钮，同步补充 `en.ts` 与 `zh.ts` 文案
- **验收**
  - 点「始终允许」后，`GET /api/permission/saved` 返回对应规则且设置页可见
  - 点击撤销后，对应记录删除；再次触发同类工具调用应重新弹出授权询问

---

## 2. UI `solid/reactivity` 告警收尾

- **优先级**：中低（建议按风险分级清理，而非机械追求 0 warning）
- **预估工作量**：高（涉及 118 个文件、多处生命周期注册逻辑，误改容易切断响应式依赖）
- **现状**（最新实测：`ui/eslint.config.js` 保持 `"solid/reactivity": "warn"`，不改规则）
  - 全仓剩余 **317 条** `solid/reactivity` 告警，分布在 **118 个文件**（已较初版基线 457 条下降 140 条）：

| 规则 messageId | 条数 | 说明与评估 |
| --- | --- | --- |
| `untrackedReactive` | 205 | 多数为将 `props.x` 提取到局部常量后消费，需逐个区分「刻意一次性读取」与「真正漏追踪」 |
| `badUnnamedDerivedSignal` | 82 | 匿名派生表达式，改动琐碎、实际运行时风险低 |
| `shouldAssign` | 11 | 对象字面量内直接调用 `createMemo(...)`，易机械提取、风险低 |
| `staleCapture` | 7 | **高价值排查项**：effect 捕获了可能变化的值，易引发真实状态陈旧 bug |
| `expectedFunctionGotExpression` | 6 | **高价值排查项**：需确认调用点是事件回调还是注册逻辑 |
| `noAsyncTrackedScope` | 4 | 传给组件的 `async` 回调，需确认是否在 tracked scope 内 |
| `badSignal` | 2 | 零星个案 |

  - 告警最集中的文件：
    - `app/src/session/timeline/message-timeline.tsx`（32）
    - `app/src/session/timeline/virtualizer.tsx`（11）
    - `app/src/composer/editor/editor.tsx`（9）
    - `app/src/runtime/plugin/embeds.tsx`（9）
    - `session-ui/src/components/markdown.tsx`（8）
    - `app/src/session/screen.tsx`（7）
    - `app/src/workspaces/files/model.tsx`（7）
- **建议策略**
  1. 优先处理高风险子类：`staleCapture`（7）与 `expectedFunctionGotExpression`（6），并补齐行为回归测试
  2. 顺手收口低风险机械项：`shouldAssign`（11）
  3. 其余 `untrackedReactive` / `badUnnamedDerivedSignal` 随功能触达对应文件时增量修复，**不要**为了 `--max-warnings 0` 批量套 `untrack` 导致依赖断裂
- **约束**
  - 不改 `ui/eslint.config.js`，不使用 `eslint-disable` 批量压告警
  - `message-timeline.tsx` / `virtualizer.tsx` 中滚动 ref 与 `setPage`/`setRevealMessage` 等注册和 cleanup 必须成对保持

---

## 3. 自定义 PTY 执行器与交互式终端接入

- **优先级**：低（按需实施）
- **预估工作量**：中（1–2 天，核心作业管理与进程树回收已就位，只需接入 PTY 后端与前端交互终端）
- **已完成前置基础**
  - 纯 Go 异步后台作业内核已落地于 `internal/jobs`（`PipeRunner` 管道执行 + `OutputBuffer` 4 MiB 游标缓冲 + `Manager` 并发上限/淘汰回收 + `suture` 根监管树优雅停机）
  - `shell` 工具支持 `background` / `wait_ms`、默认 60s 前台窗口到期自动转后台、以及用户中途 Steer 时自动转后台不丢进度；新增 `job` 控制工具（`list` / `output` + `wait_for_pattern` / `stop`）
  - 后台作业完成通过 `synthetic` 收件箱自动唤醒会话；`experimental.job.list` / `cancel`、`experimental.job.updated` SSE 及 `shell.*` 接口镜像已打通
- **后续 PTY 接入抓手（代码已留 `TODO(pty)` 锚点）**
  1. **执行器插拔点**：`internal/jobs/runner.go`
     - 实现自定义 `PTYRunner` 满足 `jobs.ProcessRunner`，按 `RunSpec.PTY` 分发（Windows ConPTY / Unix ptmx 或自定义 PTY 后端）
     - 通过可选扩展接口（如 `InteractiveHandle`：`WriteInput([]byte) error`、`Resize(cols, rows int) error`）对 `ProcessHandle` 做类型断言，无需改动 `Manager`、自动转后台、inbox 回注与前端作业列表
  2. **工具参数透传**：`internal/tools/shell/shell.go`
     - 在 `arguments` 与 `executeManaged` 中透传 `pty: true` 至 `jobs.RunSpec`
  3. **Web 交互终端**：`api/contractimpl/shell_http.go`
     - 新增 WebSocket/SSE 交互式输入与 resize 端点时，直接复用 `d.Jobs` 托管生命周期、会话隔离与跨平台进程组回收

---

## 4. 真机验收与待观察项

- **多引擎 Web 搜索与 Windows 托盘实机验收**（编码已完成，待人工验收）
  - Web 搜索各引擎适配器（`internal/tools/web/`）的实网连通性与限流表现在实际部署网络环境中核验
  - Windows 交互托盘（含「显示终端窗口」默认隐藏切换、资源管理器右键菜单、选择文件夹）与 Windows 系统服务模式（`--install` / `--uninstall`）需在 Windows 实机验收
- **Solid owner 告警**（低优先级 / 观察项）
  - 标题栏与插件 store 已有前置补丁，目前无法稳定复现；若后续再次出现，记录浏览器完整调用栈后再按实际 owner 生命周期修复
