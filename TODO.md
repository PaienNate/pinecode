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

## 2. Solid 警告：`computations created outside a createRoot or render will never be disposed`

**现状**

控制台反复刷这条警告，栈都指向既有代码，不是最近改动引入的：

| 位置 | 说明 |
|---|---|
| `ui/packages/app/src/shell/titlebar/tab-strip.tsx:177` | `dragging` —— 在 `onPointerMove` 事件处理器里建 memo |
| `ui/packages/app/src/shell/titlebar/tab-strip.tsx:273` | `active` —— 在事件回调里建 memo |
| `ui/packages/app/src/runtime/plugin/host.tsx:967,1006` | `createRenderEffect` / `createMemo` 在 `untrack` 的异步链里建 |
| `ui/packages/app/src/runtime/plugin/stores.ts:284` | 被 host.tsx 的 `prepare` 调用 |
| `ui/packages/app/src/shell/commands/dialog.tsx:317-319` | `memo` 建在 `children` 的计算中 |

**影响**

- 这些 memo **永远不会被释放**，长会话里持续增长（内存泄漏，不只是噪音）
- 更麻烦的是它会淹没真实错误：这次 `api.permission.reply is not a function` 就混在这堆警告里

**要做**

按 AGENTS.md 里「State Machines」的思路改：**memo 只在组件作用域内创建一次**，事件处理器里改为写 signal，由预先建好的 memo 去读。
实在需要在回调用局部响应式的，用 `createRoot` 包起来并在 `onCleanup` 里 `dispose()`。

**验收**

- 拖动标签、切换对话、开合对话框，控制台**不再出现**该警告
- 检查一遍没有新增的未释放计算（可用 Chrome 的 Performance/Memory 面板，或连续操作后看 heap 是否单调增长）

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

## 4. `session.compact` 只写检查点，没有真正压缩上下文

**现状**

`api/contractimpl/session_ops.go` 的 `sessionCompact`：

1. 往日志追加一条 `compaction` 条目
2. 摘要内容是 `"N messages compacted"`（计数，**不是语义摘要**）
3. 发布 `session.compacted` 事件

**影响**

`/compact` 看起来生效（时间线出现检查点），但**上下文没有变小**，解决不了
"上下文快满了"这个真实需求。`replayMessages` 仍然按 `replayLimit` 重放全部消息。

**要做**

1. 一次摘要请求：复用 `llm.NewProvider` + 非流式 `Stream`，把当前窗口压成一段摘要
2. 裁剪 replay 窗口：`replayMessages` 读到最近的 `compaction` 条目时，用它的摘要替换
   它之前的全部消息
3. 摘要失败要如实报错，不能退化成计数（现在的计数摘要会掩盖失败）
4. 需要额外接线：compaction 作为 inbox item 的推进（原版走 `promote` 边界）

**验收**

- 触发 compact 后，下一次 prompt 的请求体里消息条数明显下降
- 摘要内容能回答"之前聊了什么"，不是一条计数
- 摘要请求失败时返回明确错误，且不写检查点

> 决定：本批只交付结构性检查点，真正的压缩另行排期。已记入
> `docs/session-inbox-gap.md` 缺口 #2。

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

## 5. `subagent`（`spawn_agent`）不实现

**现状**

- 前端有专用 UI：`session-ui/src/tools/tool-renderer.tsx:2009` 注册 `subagent` 渲染器，
  用 `taskSession()` 按 `parentID` 找子会话、按描述前缀匹配标题
- 后端没有对应工具；`internal/tools/builtin.go` 的 loadout 里没有 `spawn_agent`
- 参考实现：`coddy-agent/internal/tools/spawn_agent.go`（138 行）+
  `coddy-agent/internal/subagents/`，但依赖 session 的父子模型

**为什么本批不做**

需要先给 session 加 `parentID` 关系（schema 改动）、子会话工具集裁剪（否则递归 spawn）、
以及父会话里把子会话产出折叠成一行。这是三项独立的结构改动，不是加一个工具。

**要做（另排期）**

1. `session` 表加 `parentID` + 迁移；`session.create` 支持带 parent
2. 子会话 loadout 去掉 `spawn_agent`（防递归）
3. 移植 `coddy-agent/internal/tools/spawn_agent.go`，把 `internal/subagents` 的
   Env 依赖换成 pinecode 的 `tooling.Env`
4. 把子会话产出折叠成父会话的一行（前端 `subagent` 渲染器已就绪）

**验收**

- 模型调 `spawn_agent` → 生成一个 `parentID` 指向当前会话的子会话
- 子会话里 `spawn_agent` 不在 loadout 中
- 父会话时间线出现一行 `subagent`，点开能看到子会话转录

---

## 6. `websearch` 不实现（本批）

**现状**

- 前端有独立交互：`app/src/session/requests/session-websearch-dock.tsx`、
  `websearch-machine.ts`、`websearch.ts`
- 后端没有 `websearch` 工具
- 参考实现：`coddy-agent/internal/tools/web/search_*.go`（11 个 provider，
  共 9227 行）、`coddy-agent/internal/websearch.ts`（252 行）是输出语义参考

**为什么本批不做**

`webfetch` 已经覆盖「已知地址」的场景；`websearch` 要额外接一个搜索 provider
（密钥、额度、计费），并且要按前端 dock 的结果结构对齐，是独立的一批活。

**要做（另排期）**

1. 选一个 provider 落地，建议 searxng（`search_searxng.go`，97 行，自托管无密钥）
   或 exa（`search_exa.go`，82 行，质量好但要 API key）；不要整包搬 11 个
2. 输出按 `session-websearch-dock` 能读的结构对齐
3. 配置项：provider、endpoint、密钥

**验收**

- 模型调 `websearch` → 前端 websearch dock 出现结果列表
- 结果能点开/复制；失败时有明确错误

---

## 顺带记录（不一定要做）

- `read` 工具读图片时走 `Env.AttachImage`，我们这里是 `nil`，所以图片按二进制拒绝。要支持多模态，需要把图片放进 `AgentToolResult.Content` 的 `ImageContent`，这块要动契约与客户端渲染。
- shell 只实现了前台执行；`bgtask` 那套后台作业、进程组回收没有移植。
- `todo/plan` 系列工具依赖 ACP 的计划推送通道，属于计划面板的活，未移植。
