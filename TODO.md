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

## 顺带记录（不一定要做）

- `read` 工具读图片时走 `Env.AttachImage`，我们这里是 `nil`，所以图片按二进制拒绝。要支持多模态，需要把图片放进 `AgentToolResult.Content` 的 `ImageContent`，这块要动契约与客户端渲染。
- shell 只实现了前台执行；`bgtask` 那套后台作业、进程组回收没有移植。
- `todo/plan` 系列工具依赖 ACP 的计划推送通道，属于计划面板的活，未移植。
