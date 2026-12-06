# Session Inbox：opencode 原版 vs 我们的实现

这份文档只讲一件事：**inbox 的事件与操作，原版有什么、我们现在有什么、还缺什么。**
写它的起因是一次踩坑：停止按钮点了没反应、`/` 菜单是空的，两者都返回 200，
看起来像「功能正常但没有数据」，实际是「契约声明了、后端没实现」。inbox 也差点
走进同一个坑，所以这里把差异写死。

- 原版：`/home/pinenut/GolandProjects/opencode`（`packages/schema/src/session-event.ts`、`packages/core/src/session/inbox.ts`）
- 我们：`api/contractimpl/inbox.go`、`api/contractimpl/prompt.go`、`model/session_inbox.go`

---

## 1. 事件类型：四个，全都有

opencode 的 inbox 事件定义在 `packages/schema/src/session-event.ts:214-241`，
全部是 `Event.durable(...)`。我们四个都已实现并实测。

| 事件 | opencode 载荷 | 我们的载荷 | 状态 |
|---|---|---|---|
| `session.inbox.enqueued` | `{ inboxID, item: SessionInbox.Item }` | `{ sessionID, inboxID, item: {type, delivery, payload} }` | ✅ 一致（我们多带 `sessionID`，前端本来就用） |
| `session.inbox.delivered` | `{ inboxID }` | `{ sessionID, inboxID }` | ✅ 一致 |
| `session.inbox.cancelled` | `{ inboxID }` | `{ sessionID, inboxID }` | ✅ 一致 |
| `session.inbox.delivery.changed` | `{ inboxID, delivery }` | `{ sessionID, inboxID, delivery }` | ✅ 一致 |

> 原版没有「reorder 事件」。重排在原版也是客户端行为，服务端只提供列表与两处变更
> （delivery / cancel），顺序靠入库顺序。

### 前端对这些事件的消费位置（用来判断改坏没有）

| 事件 | 前端处理 |
|---|---|
| `enqueued` | `data.ts` → `admitLocal(item)`，时间线出现「等待投递」行 |
| `delivered` | `data.ts` → 从 pending 移除、把该行移入历史位置 |
| `cancelled` | `data.ts` → `retractLocal`，撤回乐观行 |
| `delivery.changed` | `data.ts` → `updatePending(...)`，队列面板上的投递方式跟着变 |

---

## 2. 操作（HTTP 端点）

| 操作 | opencode | 我们 | 状态 |
|---|---|---|---|
| `session.inbox.list` | ✅ | ✅ `inboxPending` | 已完成 |
| `session.inbox.cancel` | ✅ | ✅ 标记 `cancelled` + 发事件 | 已完成 |
| `session.inbox.update`（改名 delivery） | ✅ | ✅ + 发事件 | 已完成 |
| **reorder（拖拽重排）** | 无独立端点，前端用「取消+重新投递」实现 | ✅ 同样用取消+重新投递，所需端点齐备 | **不是缺口**（实测 PASS，见 §8） |
| `session.command`（走 inbox 的命令） | ✅ | ✅ | 已完成 |
| `session.compact`（compaction 作为 inbox 项） | ✅ 有真正的上下文压缩 | ⚠️ 只写检查点 | **语义欠缺，见 §5** |

---

## 3. 结构性差异：durable vs 直推

这是最容易被忽略、也最难补的一条。

| | opencode | 我们 |
|---|---|---|
| 事件持久化 | `Event.durable`，进事件存储，带 `seq` | `PublishTypedEvent` 直推内存 hub |
| 事件丢失 | 不会：可重放 | **会**：订阅者缓冲（64）满了直接丢弃（`hub.go` 注释明说「慢订阅者丢事件，不阻塞回合」） |
| 重连恢复 | 按 `seq` 续读 | 靠客户端重新 `session.inbox.list` 全量对齐 |
| inbox 状态权威 | 数据库 + 事件流 | 数据库（`session_inbox` 表），事件只做通知 |

**影响**：如果一个慢标签页漏掉了 `session.inbox.delivered`，它不会自己纠正，
要等到下一次重新拉取列表。原版靠事件重放自动收敛。

**当前可接受的理由**：客户端在消息同步时会重新读 inbox（`data.session.pending.sync`），
所以丢事件表现为「延迟一下」而不是「永久错」。但这是**靠客户端兜底**，不是服务端保证。

---

## 4. 队列语义差异

| 语义 | opencode | 我们 |
|---|---|---|
| `steer` | 下一次模型调用前送达，即使回合进行中 | ✅ 映射到 `piagent.Steer()`（loop 在工具调用之间取） |
| `queue` | 当前工作结束后送达，一次一条 | ✅ 映射到 `piagent.FollowUp()`（`followUpMode=one-at-a-time` 由 pi 保证） |
| 回合结束后仍排队的项 | 下一个 drain 边界继续推进 | ⚠️ 见下 |
| 按 id 删除队列里的某一条 | 支持 | ⚠️ 只能标记行；pi 队列无 remove API，只能整队清空 |
| 跨回合持久排队 | 支持（inbox 是权威，drain 循环推进） | ⚠️ 只在「下一回合开始时」推进 |

### 4.1 回合结束时的结算

我们的实现（`prompt.go`）在回合收尾处把该会话**所有** pending 项标记为 delivered。
理由是：交给 pi `FollowUp()` 的项会在本回合结束时被 drain 掉，不结算就会永远显示
「等待中」。代价是：如果某个项既没进 `Steer` 也没进 `FollowUp`（例如回合检查与入库
之间存在窄窗口），它也会被一并结算。

### 4.2 取消只能标记，不能从 pi 队列里摘掉

`session.inbox.cancel` 把行标成 `cancelled` 并发事件，但**已经交给 pi 队列的那一份
摘不掉**——`pi-agent-core` 的队列只有 `enqueue/peek/drain/clear`，没有按 id 删除。
所以用户取消一条已经 steer 进回合的消息，它会仍然被模型看到。要彻底解决，需要
我们自己在投递前多一层「投放决定」缓冲（不要提前交给 pi）。

---
### 4.3 回合进行中，前端先自己持有消息（实测结论）

这条是排查「Ctrl+Enter 看不出区别」时查出来的，记下来省下一次弯路。

用 CDP 的 `Network.requestWillBeSent` 抓 `/api/session/{id}/prompt` 的请求体，实测：

```
A) 空闲 Enter        → {"delivery":"steer","text":"IDLE-PROBE"}
B) 运行中 Ctrl+Enter → 期间无请求；回合结束后冲刷 → {"delivery":"queue","text":"B-CTRL-MSG"}
C) 运行中 Enter      → 期间无请求；回合结束后冲刷 → {"delivery":"steer","text":"A-PLAIN-ENTER-MSG"}
```

结论：

1. **回合进行中按 Enter / Ctrl+Enter 不会立刻发请求**：消息由前端
   `composer/queue` 在本地持有，此刻服务端 `session.inbox` 是空的。所以
   「浏览器里看不到 pending」是设计如此，不是后端失效。
2. **投递方式在发送时决定，并出现在请求体的 `delivery` 字段**：
   Ctrl+Enter → `queue`，Enter → `steer`。要验证切换是否生效，看这个字段，
   不要看 `session.inbox.list`。
3. 判定规则（`queue-machine.ts:387`）：
   `delivery = working ? behavior : "steer"`，
   `alternate = working ? (behavior === "queue" ? "steer" : "queue") : undefined`。

---

## 5. `session.compact`：结构性检查点，不是压缩

opencode 的 compact 会真正生成摘要并裁剪上下文。我们的实现只做：

1. 往日志追加一条 `compaction` 条目；
2. 摘要内容是 `"N messages compacted"`（计数，不是语义摘要）；
3. 发布 `session.compacted` 事件。

**它不会让上下文变小**，因此不能解决「上下文快满了」这个实际需求。
补法：需要一次摘要请求（复用 provider）+ 按摘要重写 replay 窗口，属于新功能，
已记入 `TODO.md`。

---

## 6. 缺口清单（按影响排序）

| # | 缺口 | 影响 | 补法 |
|---|---|---|---|
| 1 | `compact` 不压缩上下文 | `/compact` 形同虚设 | 摘要请求 + 裁剪 replay 窗口 |
| 2 | 事件不 durable | 慢订阅者漏事件，靠客户端重读兜底 | 事件落库（`seq`）或 inbox 列表带版本号 |
| 3 | 取消摘不掉已投递的队列项 | 取消了但模型仍看到 | 我们侧加投递缓冲，不提前交给 pi |
| 4 | 非 user 类型（compaction/move）的 list 载荷是通用 map | 队列面板对这两类渲染不完整 | 按 `SessionInbox.Item` 联合类型逐项投影 |
| 5 | 队列不跨回合持久推进 | 回合结束后排队的项要等下一次 prompt | 回合收尾时推一项并续跑（有界循环） |

> reorder 曾被我列为缺口 #1，**已澄清不是缺口**：前端用「取消 + 重新投递」实现，
> 所需端点我们都有，实测通过（见 §8）。

---

## 7. 复现这份对比的方法

```bash
# 我们的四个事件
grep -rn 'session.inbox\.' --include=*.go api/contractimpl/

# 原版的四个事件定义
sed -n '205,245p' /home/pinenut/GolandProjects/opencode/packages/schema/src/session-event.ts

# 原版也没有 reorder 端点：重排是前端的「取消 + 重新投递」
grep -rn 'reorder' /home/pinenut/GolandProjects/opencode/packages/app/src/session/composer/queue-machine.ts
# → reorder.requested / reorder 操作，最终走 admit/withdraw，不经过任何 reorder 端点
```

---

## 8. reorder 实测记录（2026-12-05）

结论：**重排不需要新端点，用既有三个端点即可，且已落库（刷新不回退）。**

脚本 `/tmp/reorder-test.sh` 的流程，与前端 `queue.ts` 的 `rewrite()` 一致：
`session.inbox.list` → `session.inbox.cancel` 取消变更后缀 → `session.prompt`
按新顺序重新投递。

```
=== 起一个长回合，让后续消息进入队列 ===
入队顺序:   A=msg_57cdd98c36926f4b B=msg_5061e4a78608ea47 C=msg_17a88f67ec1d09d3
服务端顺序: msg_57cdd98c36926f4b,msg_5061e4a78608ea47,msg_17a88f67ec1d09d3
=== 模拟前端 rewrite：取消全部，按 C,A,B 重新投递 ===
重新投递后: msg_c8bfda92013f9a98,msg_b3f24cf46a9d4924,msg_29d74c642dc1f006
=== 期望顺序: msg_c8bfda92013f9a98,msg_b3f24cf46a9d4924,msg_29d74c642dc1f006 ===
结果: PASS —— 重排通过既有端点生效，且已落库（刷新不回退）
回合结束后 pending: 0
```

**什么时候才值得加 reorder 端点**：队列长到一次拖拽会放大成大量 admit/cancel
（每次一条 DB 写 + 一个事件）时。当前规模下加端点属于过度设计。

**注意**：前端 `rewrite()` 在队列里存在非 user 的控制项时会直接拒绝重排
（`Queued control items block reordering`），这是保护，不是缺陷。
