# TODO

待办事项。做之前先读 `AGENTS.md`（环境、调试方法、项目坑），这里只记「已知问题 + 验收标准」。

---

## 1. `permission.saved` 没有撤销入口

**现状**

- 契约只有读：`permission.saved.list`（`api/contract/ops_permission.go:52`）
- 实现在 `api/contractimpl/permission.go`：`permissionSavedList`
- 点「始终允许」会往 `permission_saved` 表写一行（项目级，`projectID` 维度）
- **没有删除操作**，也没有对应的 UI

**影响**

用户点错一次「始终允许」，该动作就在这个项目里永久放行了，只能改数据库才能恢复。
验证时留下的一条还在：

```
action=edit  resource=*  projectID=aa38dd6c268d5916a9282d4fd7aff8cdd7f3be29
```

**要做**

1. 契约加 `permission.saved.remove`（例如 `DELETE /api/permission/saved/{id}`），沿用 `opsway` 现有写法
2. `api/contractimpl/permission.go` 实现 handler，删除后不需要发事件（读接口会重新拉）
3. UI：设置里「已保存的权限」列表 + 删除按钮；`ui/packages/app/src/settings/` 下新建
4. 重新生成客户端：`cd ui && pnpm generate`（三步链路见 AGENTS.md）

**验收**

- 点「始终允许」→ `GET /api/permission/saved` 出现一行
- 移除该行 → 再次触发同类工具调用，**应重新询问**
- 没有任何残留的 `permission.reply` 之类路径错误（用 AGENTS.md 里的取值路径扫描法复扫）

---

## 2. Solid owner 告警（暂不排修）

标题栏和插件 store 已有针对性补丁，目前未确认仍能复现。若告警重现，先记录浏览器完整调用栈，再按实际 owner 生命周期修复。

---

## 3. ~~inbox 队列重排没有端点~~（已澄清：不是缺口，无需改动）

> 这一节原先记为「缺 reorder 端点、重排不持久化」，**这个判断是错的**。
> 保留条目是为了留下更正记录，不是待办。

**实际情况**

重排**不需要** reorder 端点。前端 `ui/packages/app/src/session/composer/queue.ts`
的 `rewrite()` 用「取消 + 重新投递」实现，源码注释写得很清楚：

```
// Existing inbox APIs cannot reorder rows, so replace only the changed suffix.
```

它需要的三个端点我们都已实现：`session.inbox.list`、`session.inbox.cancel`、
`session.prompt`（重新投递）。重新投递产生的新行排在队列尾部，所以新顺序**就是**
数据库里的顺序，刷新不会回退。原版 opencode 走的也是同一条路（`queue-machine`
的 `reorder.requested` → `reorder` 操作，最终 admit/withdraw），同样没有 reorder 端点。

**实测（`/tmp/reorder-test.sh`）**

```
入队顺序:   A=msg_57cd… B=msg_5061… C=msg_17a8…
服务端顺序: msg_57cd…,msg_5061…,msg_17a8…
取消全部后按 C,A,B 重新投递 → msg_c8bf…,msg_b3f2…,msg_29d7…
结果: PASS —— 重排通过既有端点生效，且已落库（刷新不回退）
```

**结论**：无待办。若将来队列很长、重排会放大成大量 admit/cancel（每次都是
一次 DB 写 + 一个事件），那时才值得增加 reorder 端点；当前规模下属于过度设计。

---
---

## 4. 上下文语义压缩（已完成）

**已完成**

压缩已从"只有检查点"变成真正可用并完整接线：

- `internal/agent`：上下文估算、切点选择（永不落在 toolResult）、结果驱逐、
  结构化摘要请求、`WorthFolding` 守卫
- 三条触发都接到同一套实现：自动（`PrepareNextTurn` 每步之后 +
  `compactBeforePrompt` 新提问之前）、手动（`session.compact`）、
  溢出（`RecoverOverflow` 折一次并重试该步）
- 存储沿用 append-only：`compaction` 条目带 `firstKeptEntryID`，
  `replayMessages` 从该位置起读，摘要以 user 消息注入
- 结果驱逐挂在 `TransformContext`，纯投影不改历史
- `compaction.limit` 作为重放条数的兜底已接上

真服务端实测（自动触发，全程未调用 `/compact`）：

```
AUTO FOLD at seq 5 | tokensBefore 78230
input 58158 → 14181（-76%），压缩后模型仍答对暗号 RED-HAWK-77
```

---

## 7. 分支摘要（pi 的 `/tree`）不做

**现状**

pi 原版有两种摘要机制：压缩（本仓已实现）和**分支摘要**——用 `/tree`
切到另一条分支时，把要离开的那条分支摘要成上下文注入新分支。

**为什么不做**

它要求会话是一棵树：`session_entry` 里虽然有 `parent_id`，但重放和投影
都是线性读一条链，没有"当前分支"的概念。要做就得先引入分支切换、
分支视图和重放路径，属于另一套结构改动，不是摘要本身的事。

**要做的话**

1. 会话树投影：按 `parent_id` 还原分支，`session.get` 给出一条链
2. `/tree` 切换 + 分支摘要请求（复用 `internal/agent` 的摘要模板）
3. 重放按"当前分支"走，而不是 `seq` 全量

---

## 5. 通用 `spawn_agent`（撤下）

按 OpenCode 对接方向，不另实现通用 `spawn_agent`。现有团队委派与子会话机制保留。

## 6. 多引擎 Web 搜索与 Windows 服务托盘

实现和操作说明见 [Web 搜索与服务托盘](docs/websearch-and-serve-tray.md)。搜索适配器的实网表现从部署所在地检测；Windows 交互及系统服务模式需要在 Windows 单独验收。

## 8. UI `solid/reactivity` 告警收尾（进行中，未完成）

**目标**：把 `ui` 全量 ESLint 的 `solid/reactivity` 告警修到 0，且**不改规则**——
`ui/eslint.config.js:80` 保持 `"solid/reactivity": "warn"`（`eslint --print-config` 实测仍是 `[1]`），
不恢复 `82c5bc4` 回滚掉的 `untrack` 类 codemod（在 effect/memo/JSX 里加 `untrack` 会切断依赖）。

**进展**

- 首轮 127 条高价值修复（含复审调整与 6 个回归测试）已拆分为独立提交并合并至 `master`（告警从 457 降至 330）
- 同期完成面向 Web-only + 嵌入式单二进制的技术债清理（默认跳过嵌入 sourcemap、按需加载 Sentry、清理 `@opencode/util` 纯 Node 遗留与 157 个无用 npm 包）

**当前实测（`--max-warnings 0` 仍失败，仅因还有 warning，不是 ESLint 报错）**

```
zsh -lic 'cd ui && pnpm lint --cache --cache-location /tmp/pine-react-wt-eslint-cache \
  --format json --output-file /tmp/pine-mcp-lint.json --max-warnings 0'
→ exit 1：0 errors / 330 warnings，分布在 124 个文件
（基线：主仓 457 warnings / 0 errors，净减 127）
```

按规则分布：

| 规则 messageId | 条数 | 含义 |
| --- | --- | --- |
| `untrackedReactive` | 212 | 把 `props.x` 读进常量后，才在 effect/memo/JSX/回调里消费 |
| `badUnnamedDerivedSignal` | 86 | 未具名派生值（memo/回调表达式） |
| `shouldAssign` | 11 | 对象属性上直接写 `createMemo(...)` |
| `expectedFunctionGotExpression` | 8 | 事件/注册位点收到函数表达式，语义待逐个核对 |
| `staleCapture` | 7 | effect 捕获了会变化的值 |
| `noAsyncTrackedScope` | 4 | 传给组件的 `async` 回调 |
| `badSignal` | 2 | 未细分 |

告警最密文件（继续从这里下手）：

```
32 app/src/session/timeline/message-timeline.tsx
11 app/src/session/timeline/virtualizer.tsx
 9 app/src/runtime/plugin/embeds.tsx
 9 app/src/composer/editor/editor.tsx
 8 session-ui/src/components/markdown.tsx
 8 app/src/providers/connect/dialog.tsx
 7 app/src/workspaces/files/model.tsx
 7 app/src/session/screen.tsx
 6 ui/src/components/image-preview.tsx
 6 session-ui/src/message/message-content.tsx
 6 gui-plugins/src/details/server-panel.tsx
 6 app/src/session/composer/spring-height.tsx
```

**已完成并验证的批次**（都在上面那棵树里）

- 事件转发类：`session-ui/components/file-search.tsx`（新增 `file-search.test.tsx`，修复前失败）、
  `line-comment.tsx`、`ui/components/scroll-view.tsx` 六个 viewport 事件走既有 `forward()`、
  `dock-prompt.tsx` 元组 `JSX.EventHandlerUnion` 分派，以及 sessions/new-session/team-dialog/titlebar/file 等十处绑定
- context/提供者类：`DataProvider` 改 getter、`theme/context.tsx`、`ui/context/i18n.tsx`（`createMemo` 缓存 `createUiI18n` 后再交 `mergeProps` 代理，避免高频读 `i18n.t` 重复分配，
  新增 `i18n-provider.test.tsx` 红→绿并校验只构建一次）、`toast.tsx`（provider 持有 `props` 而不是取一次 id，
  新增 `close-button.test.tsx` 红→绿）、`runtime/plugin/panels.tsx`（8 条清零，含 `MobilePanel` 的 `sidebar`/`open`）
- 派生值具名：`settings/model.tsx`、`shell/state/layout.tsx`、`extension-load.tsx`、`auto-tab-sections.tsx`、
  `line-comment-annotations{,-v2}.tsx`、`home/sessions`、`home/projects/view.tsx`（`HomeProjectSlot` 仅对同 worktree 复用 `previous`）、`use-filtered-list.tsx` 等
- 初始化快照（仅此处用 `untrack`）：`add-dialog.tsx`、`team-dialog.tsx` 草稿种子、
  `animated-number.tsx`/`motion-spring.tsx` 初值（补全 `untrack` 防止外层误订阅）；`rolling-number.tsx` 改用 `on()` 前值并在 `prev === undefined` 时同步首帧文本（新增测试）
- 显示逻辑：`avatar.tsx`（新增 `avatar.test.tsx`）、`site-icon.tsx` 按 `mode === "site"` + `host` 派生加载态并按 host 保存失败状态
  （新增 `site-icon.test.tsx` 红→绿，修复换站点串站与切换 `mode` 后状态残留）、
  `settings/search-empty.tsx` 只在截短时存文本、`account-name.tsx` 的初始 `open` 用 `untrack(() => props.value)`、
  `search-list.tsx` 的 `onClose` 用 getter（保留 `createTypeahead` 只有存在回调时才拦截 Escape 的语义）
- MCP 登录两端：`providers/connect/mcp-sign-in.tsx` 保持原 props 签名并以 `attempt()` 函数按次读取（不再改 `mcp.tsx`），
  只初始化读一次的 `url`/`lifetime` 显式用 `untrack`，`sync`/`close` 延迟到调用时；`gui-plugins/details/server-panel.tsx` 同改

验证证据（最新复审后）：

- 类型检查：`pnpm -r typecheck` 全 10 包通过（0 errors）
- 构建：`pnpm build` 通过
- 测试：受影响包与模块全量单测通过（`ui`/`session-ui`/`gui-plugins` 161 文件 / 1855 tests，`app` 改动域 215 文件 / 2102 tests，含全部 6 个新增回归测试）

**还没做**

1. 继续把 330 条修完，重点：
   - `message-timeline.tsx`（32）：`props.data`/`title` 是同一个 controller 拆出来的访问器；
     滚动 ref 注册、`setPage`/`setRevealMessage` 等注册与 cleanup 必须成对，**不能**统一包 `untrack`
   - `virtualizer.tsx`（11）：约 668–724 行注册 ref/方法、1301–1304 行 cleanup，同属注册语义
   - `embeds.tsx`（9）、`host.tsx`、`plugins.tsx`、`root.tsx` 的 `expectedFunctionGotExpression`：先确认是「注册」还是「事件」
   - `staleCapture`：`search-bar.tsx` 的 `const c = props.controller`（控制器持有输入框 ref，换控制器要定旧 ref 所有权）、
     `selection.tsx` 的 `workspace()`、`panel-trigger.tsx` 的 `label()`
   - `dropzone.tsx` 的 `props.identity`：`runtime/animated-presence.ts` 用 `identity !== undefined` 判断，别改成永真函数
   - `editor.tsx`（9）、`spring-height.tsx`（6，状态机初始化 + frame/listener）、`image-preview.tsx`（6，媒体元素监听）
   - `noAsyncTrackedScope`（4）：`workspace/selector.tsx`、`personal-files/route.tsx`、
     `connect/mcp.tsx`、`server-panel.tsx` 的 async 回调，需确认是否真在 tracked scope（可能需保持现状）
2. 补前几批欠的行为验证：Home 同一 worktree 保持行不重挂、scroll-view 元组转发、
   表单上游变化不覆盖草稿、context 缺失/替换时的兜底
3. 最终树重跑：全量严格 lint（`--max-warnings 0` 必须真的 0）、`pnpm test`、
   `pnpm typecheck`、`pnpm build`
4. 更新 `docs/superpowers/plans/2026-12-07-ui-reactivity.md` 的 ledger（目前只有 Task 1 记录），再做 review；
   **不要**主动 merge / push（收尾由用户选）

**约束**

- 不改 `ui/eslint.config.js`，不用 `eslint-disable` 批量压告警
- 不删/跳过测试、不改断言预期来「通过」
- 前端验证用工作树自己的产物和临时端口，**不要重启现有 app / server**（`ui/packages/app/AGENTS.md`）

---

## 顺带记录（不一定要做）

- `read` 工具读图片时走 `Env.AttachImage`，我们这里是 `nil`，所以图片按二进制拒绝。要支持多模态，需要把图片放进 `AgentToolResult.Content` 的 `ImageContent`，这块要动契约与客户端渲染。
- shell 只实现了前台执行；`bgtask` 那套后台作业、进程组回收没有移植。
- `todo/plan` 系列工具依赖 ACP 的计划推送通道，属于计划面板的活，未移植。
