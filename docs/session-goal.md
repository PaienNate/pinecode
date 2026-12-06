# Session Goal 开发文档

> 状态：设计定稿，待实施
> 读者：任何要接手实现、评审或维护这个功能的人。不需要读过多轮讨论的上下文。
> 前置阅读：仓库根 `AGENTS.md`（环境、契约链路、验证要求）、`ui/packages/app/AGENTS.md`（前端状态机与时间线）。

---

## 1. 这个功能是什么

一个会话级的**完成条件**：用户设一个目标，之后每个回合结束时由**独立模型**判定目标是否完成；未完成就自动开下一回合，直到完成、判定为不可能、预算耗尽或用户干预。

```text
/goal 让 test/auth 下所有测试通过，并且 lint 干净
```

三条铁律，后面所有设计都由它们推导：

1. **判定不信 worker 的自述**，只看 harness 能重建出来的证据。
2. **状态进会话日志**，不引入新表；刷新、rewind、重建都走既有路径。
3. **续跑是"再开一个回合"**，不是在同一个回合里硬撑。

---

## 2. 目标与非目标

### 目标

- 一个目标能被设置、暂停、恢复、清除、自动达成
- 每回合结束自动判定，未达成自动续跑
- 判定输入是有预算上限的**证据摘要**，不是全量对话
- 有明确的护栏：续跑上限、无进度检测、token 预算、错误分类
- 状态可被客户端读到，UI 能显示当前目标与最近一次判定原因
- 所有状态随会话日志持久化，重启不出错

### 非目标（明确不做）

| 不做 | 理由 |
|---|---|
| 通用 hook / 插件系统 | 为一个功能引入扩展面，成本远大于收益 |
| worker 自评（工具自报完成） | 本项目是多 provider 网关，worker 模型不可控，无法保证 prompt 规程被遵守 |
| 目标跨子会话 / fork 继承 | `fork` 的语义是"从这里分开"，继承目标会让分支互相干扰 |
| goal chain（达成后自动开下一个会话） | 独立特性，P4 再议 |
| 改 `piagent` 内部循环结构 | 现有 `End` / followUp 语义已够用，改 loop 是最贵的选择 |

---

## 3. 现状基线（实施前必须确认的代码事实）

这一节是文档的地基。**每一条都带文件行号**，实施时先对照，代码变了就先更新本节。

### 3.1 一个回合怎么跑

`api/contractimpl/prompt.go:99` 的 `sessionPrompt` 是唯一的回合入口。它按顺序做：

| 步骤 | 位置 |
|---|---|
| 读会话行、选 provider/model | `prompt.go:99-140` |
| `replayMessages` 从日志重建消息 | `prompt.go:419`（`session.ListEntries` + 只取 `message`） |
| 写用户消息 entry（用客户端给的 id） | `prompt.go:161-176` |
| 发 `session.inbox.enqueued` / `delivered` | `prompt.go:178-196` |
| 构建 loadout 与 `piagent.NewAgent` | `prompt.go:210-266` |
| 挂订阅：流式事件 → SSE + 落库 | `prompt.go:268-352` |
| 发 `session.execution.started` | `prompt.go:354` |
| **`agent.PromptText(ctx, text)`** | `prompt.go:356` |
| 发 `execution.succeeded/failed` + 写 `idle` entry | `prompt.go:358-405` |

**关键事实（已核实）**：`ctx` 由 HTTP 请求派生——`prompt.go:419` 是 `runCtx, cancel := context.WithCancel(ctx)`，全仓 `api/contractimpl` 里**没有** `context.WithoutCancel`，也没有 `go func`。客户端断开 = 回合被杀。这是 P0 必须解决的第一件事。

**但每会话回合锁已经有了**，不要重复造：`api/contractimpl/runs.go:28` 的 `runRegistry` 用 1-buffer channel 实现每会话回合槽，`acquire`（`runs.go:57`）会等待正在跑的回合结束，`errSessionBusy` 是打架后的答案。`begin`（`runs.go:89`）把 live agent 与 cancel 发布出去，`interrupt` 与 `wasAborted` 都建立在它上面。详见 3.7。

### 3.2 piagent 的回合边界

`internal/piagent/loop.go` 的 `runLoop`：

```go
// loop.go:337-345
lastCompletedTurn = &turn
decision, err := finishTurnDecision(ctx, config, turn)
if decision != nil && decision.End {
    return emit(AgentEvent{Type: EventAgentEnd, Messages: *newMessages})
}
explicitContinuation = decision != nil
pendingMessages, err = readMessages(config.GetSteeringMessages)   // loop.go:349
```

```go
// loop.go:360-378
followUp, err := readMessages(config.GetFollowUpMessages)
if len(followUp) > 0 { pendingMessages = followUp; continue }
if explicitContinuation { explicitContinuation = false; continue }
break
```

三个语义要点：

- `FinishTurn` 返回 `End: true` → 整个 `PromptText` 结束。
- `FinishTurn` 返回 `End: false` → 兑现**一次 context-only turn**（不追加消息，模型自己接着说）。
- `FinishTurn` 为 `nil`（未配置）→ 不干预；此时只要 `GetFollowUpMessages` 还有消息，循环继续。

**设计结论：本功能不使用 `FinishTurn`。** 判定要调外部模型（慢），且续跑需要带完整指令文本。这两件事都属于"回合结束后、由外部重新进入回合"，用 `runTurn` 重新调一次最干净，也避免 `End:false` 在无指令时产生一次空转回合。

### 3.3 持久化

`service/session/entry.go:34` 的 `Append`：gorm + SQLite，单事务，维护 `seq` 与 `parent_id`。`entry.go:108` 的 `ListEntries(db, sessionID, order, limit)` 读回。

当前使用的 entry 类型：`message`、`idle`、`model_change`、`compaction`（`prompt.go` 与 `message.go` 里可见）。`idle` 是回合边界标记，`message.go:103/211` 依赖它算耗时。

### 3.4 事件总线

`api/contract/hub.go`：进程内 fan-out，`contract.PublishTypedEvent(type, payload)` → SSE。已有 `session.execution.*`、`session.inbox.*`、`session.tool.*`、`message.updated`。

### 3.5 已有的 goal 残留

`internal/llm/goal_turn.go` 定义 `GoalTurn{Kind, Index, Limit, Objective, Reason, Remaining}`；`internal/llm/provider.go:107-121` 有两个字段：

```go
GoalTurn *GoalTurn `json:"goal_turn,omitempty"`  // provider.go:112
Goal     string    `json:"goal,omitempty"`       // provider.go:121
```

注释提到 `session.Manager.runSupervisedTurn` —— **本项目没有这个包**，这是从 coddy-agent 拷贝时留下的孤儿。本功能正好要用这两个字段，因此**接上而不是删除**。

### 3.6 其它可直接复用的东西

| 能力 | 位置 |
|---|---|
| 工具列表（纯函数，可过滤） | `internal/tools/builtin.go:16` `Loadout(env *tooling.Env) []piagent.AgentTool` |
| 权限申请（含无人值守分支） | `api/contractimpl/permission.go:248` `unattendedTurn()`；调用点 `prompt.go:245` |
| 选 provider/model | `prompt.go:446` `pickProviderModel`；`agentConfig().ModelSettingsFor(...)` |
| 技能目录 | `prompt.go:202` `availableSkills` / `skills.Catalog` |
| 消息 id | `prompt.go:496` `newMessageID` |
| 配置 | `internal/config/types.go:10` `Config{Providers, Models, Agent, Compaction}`；`agent.go:40` `Agent` 段 |

### 3.7 中断、队列与 inbox（影响 goal 的三件事）

**中断是一等公民**。`interrupt.go:22` 的 `sessionInterrupt` 调 `d.Runs.interrupt`，走 `run.abort()`（`runs.go:135`）：`cancel()` + `agent.Abort()` + 打 `aborted` 标记。回合收尾据此发 `session.execution.interrupted`（`prompt.go:460`），并把 idle entry 的 outcome 写成 `interrupted`（`prompt.go:504`）。

> **对 goal 的影响**：用户按 Stop 必须让 goal **暂停**，不能算失败、不能计 stall、更不能被当成 `not_met` 继续续跑。否则用户越按 Stop，agent 越要继续。

**队列已经接好**。`runRegistry.active()` 的注释写明：回合进行中到达的 prompt 交给 pi 的 steer / follow-up 队列，而不是开第二个回合。对应 `piagent` 的 `Steer`/`FollowUp`/`HasQueuedMessages`/`PeekQueuedMessages`/`WaitForIdle`（`internal/piagent/agent.go:363-394`）。

**inbox 在回合收尾会整批结算**：`prompt.go:517-524` 把该会话所有 pending 项标成 delivered。而 `session.inbox.cancel` **摘不掉已经交给 pi 队列的那一份**（`docs/session-inbox-gap.md` §4.2）。

**前端在回合中不发请求**：`docs/session-inbox-gap.md` §4.3 实测，运行中按 Enter 时消息由前端本地持有，服务端 inbox 是空的。

> **对 goal 的影响**：监督器"检查是否有用户消息排队"只能看到服务端已知的部分。**用户打了字但还没发**时，服务端看不到，goal 续跑可能正好插进去。缓解：续跑间隔、UI 明显标记自动续跑、以及续跑前检查 `pending` + `HasQueuedMessages`。

---

## 4. 设计总览

三层，互不回调：

```mermaid
flowchart TB
  subgraph L1["回合层 api/contractimpl"]
    H["HTTP handler / 监督器调用"] --> R["runTurn(ctx, sessionID, turn)"]
    R --> A["piagent agent.PromptText"]
    A --> RET["返回：outcome + 最后一条 assistant 消息"]
  end
  subgraph L2["监督层 internal/goal"]
    S["Supervisor.OnTurnEnd"] --> J["Judge（独立 provider）"]
    J --> D{"verdict"}
    D -->|not_met / insufficient| Q["写续跑消息 entry + 再调 runTurn"]
    D -->|met / impossible| C["改状态为 complete / 清目标"]
    D -->|needs_user| P["状态 paused"]
  end
  subgraph L3["状态层 service/session"]
    E["entry: type=goal（snapshot / event）"]
  end
  RET --> S
  S --> E
  Q --> R
```

职责边界：

- **回合层**只负责"跑一个回合并报告结果"，不知道 goal 存在。
- **监督层**只负责"这一算不算完、下一步做什么"，不碰 provider 细节、不碰 SSE 格式。
- **状态层**只负责 append 与读取。

一次 goal 回合的完整时序：

```text
用户 /goal <objective>
  → 解析 → 校验 judge 可用 → append goal(active, snapshot)
  → 发 session.goal.set
  → runTurn(synthetic, kind=kickoff)
       → 正常流式输出
       → 回合结束：append idle
  → Supervisor.OnTurnEnd(outcome)
       → 护栏检查（续跑上限 / 预算 / 无进度）
       → 构造 digest → Judge → verdict
       → append goal(event: check)
       → not_met ⇒ append goal(blocks+1) + 合成续跑消息 entry
                 ⇒ runTurn(synthetic, kind=continue)
       → met ⇒ append goal(complete) + 发 session.goal.ended
```

---

## 5. 数据模型

### 5.1 `GoalState`

放在 `internal/goal/state.go`。JSON 编解码，字段全部带 `json` tag。

| 字段 | 类型 | 说明 |
|---|---|---|
| `id` | string | 目标 id（`newMessageID` 同款生成） |
| `objective` | string | 目标原文，**上限 4000 字符**（与 Claude Code / coddy 一致） |
| `status` | enum | 见 5.2 |
| `reason` | string | 最近一次判定的原因，或暂停原因 |
| `model` | string | 判定用的模型引用；空表示用默认 judge 模型 |
| `blocks` | int | **连续续跑次数**（= 已判定的自动回合数） |
| `stalls` | int | 连续无进度次数 |
| `tokensBase` | int | 设目标时的用量基线 |
| `tokensUsed` | int | 当前累计（`used - tokensBase`） |
| `tokenBudget` | int | 0 表示不限 |
| `checklist` | `[]GoalItem` | 跨回合稳定的需求清单 |
| `lastCheck` | `*GoalCheck` | 最近一次判定：verdict / reason / at / model / verified |
| `setAt` / `updatedAt` | int64 | 毫秒 |

`GoalItem{ Text string; Status string }`，`Status ∈ met | unmet | unverified`。

```go
// internal/goal/types.go 示意
type GoalState struct {
    ID         string     `json:"id"`
    Objective  string     `json:"objective"`
    Status     Status     `json:"status"`
    Reason     string     `json:"reason,omitempty"`
    Model      string     `json:"model,omitempty"`
    Blocks     int        `json:"blocks"`
    Stalls     int        `json:"stalls"`
    TokensBase int        `json:"tokensBase"`
    TokensUsed int        `json:"tokensUsed"`
    TokenBudget int       `json:"tokenBudget,omitempty"`
    Checklist  []GoalItem `json:"checklist,omitempty"`
    LastCheck  *GoalCheck `json:"lastCheck,omitempty"`
    SetAt      int64      `json:"setAt"`
    UpdatedAt  int64      `json:"updatedAt"`
}
```

### 5.2 状态机

```mermaid
stateDiagram-v2
  [*] --> active: /goal <objective>
  active --> active: 判定 not_met（blocks++）
  active --> complete: 判定 met
  active --> paused: 判定 needs_user / 用户 pause / 重启恢复 / 续跑上限
  active --> limited: 预算耗尽 / 判定 impossible
  paused --> active: /goal resume
  active --> [*]: /goal clear
  complete --> [*]: 自动（保留一条已达成状态供 UI 展示）
  limited --> [*]: 自动
```

取值与含义：

| status | 含义 | 会续跑吗 |
|---|---|---|
| `active` | 进行中 | 是 |
| `paused` | 等人（用户暂停 / 需要人回答 / 重启） | 否 |
| `limited` | 预算耗尽或判定不可能 | 否 |
| `complete` | 已达成 | 否 |

**没有 `blocked`。** 卡住用 `paused` + `reason` 表达，并且只在**代码判定**"同一阻塞连续 3 轮"时才进入（见 9.2），不接受 worker 自报。理由见附录 A.4。

### 5.3 entry 编码

两个 kind，同一个 `Type: "goal"`：

```jsonc
// snapshot：设置、恢复、清除、达成。读的时候取最新一条 snapshot。
{"kind":"snapshot", "goal": { /* GoalState 或 null */ }}

// event：每次判定的增量。避免每轮重写全量。
{"kind":"event", "id":"<goal id>", "blocks":3, "stalls":0,
 "check":{"verdict":"not_met","reason":"...","at":1730000000000,"model":"..."}}
```

写 entry 一律用 `session.Append(db, sessionID, session.Entry{Type: "goal", Data: ...})`。

### 5.4 读取与重建

```go
// internal/goal/store.go
func Latest(db *gorm.DB, sessionID string) (*GoalState, error)
```

实现：`session.ListEntries(db, sessionID, "desc", N)` 取尾部若干条，遇到 `goal` 就按规则合并（snapshot 覆盖全量，event 只叠加 `blocks/stalls/lastCheck`），直到拿到 snapshot 或超过扫描上限（建议 200 条，防长会话全表扫）。

**为什么不用新表**：append-only 日志已经给了原子性、`seq/parent` 顺序、以及"随 rewind 回退"。另开一张表就要自己维护这三件事，还要写迁移。

**但"随 rewind 回退"有两种结局，必须写清楚：**

- `session.revert.commit` 调 `deleteEntriesFrom`（`session_ops.go:284`）**物理删除**边界 entry 及其之后的所有 entry。若边界早于当前 goal 的 snapshot，**goal 会直接消失**（`Latest` 返回 nil）。
- 因此：`Latest` 返回 nil 时一律当作"没有目标"，监督器静默停止，**不要**尝试用内存里的副本恢复。这也是 6.2 第 3 条"acquire 之后必须重读"的原因。
- `session.fork` 只复制 `message` 类型（`session_ops.go:120-128`：`if row.Type != "message" { continue }`），所以 goal **天生不会被 fork 继承**。这是想要的行为，但实施时**不要**"顺手"把 goal entry 也加进复制列表。

**读取还有一个上限**：`replayLimit = 2000`（`prompt.go:39`）是 entry 条数上限，`ListEntries` 取的是**最早** 2000 条（`asc` + limit）。长目标跑到超限后，worker 的重放历史会缺尾部——这属于既有缺陷，但 goal 会把它放大（见 17.1）。

---

## 6. 回合层改造（P0）

这是唯一动到现有执行路径的改动。**必须先单独上线并验证行为等价，再叠加 goal 逻辑。**

### 6.1 抽出 `runTurn`

把 `sessionPrompt` 的主体搬到一个可复用的函数，签名建议：

```go
// api/contractimpl/turn.go
type turnRequest struct {
    SessionID string
    Text      string
    Delivery  contract.SessionInboxDelivery
    ClientID  string              // 客户端乐观渲染的 id，可空
    Synthetic *goal.TurnMarker    // 非空表示不是人打的字
    Ctx       context.Context     // 调用方负责生命周期
}

func (d Deps) runTurn(ctx context.Context, req turnRequest) (*turnResult, error)
```

`turnResult` 至少包含：`AssistantMessage`（最后一条）、`ErrorMessage string`、`Tokens int`。

`sessionPrompt` 变成：构造 `turnRequest` → `runTurn` → 包装成 `SessionPromptResponse`。

### 6.2 ctx 与并发

**锁已经有了，不要再造一个。** `runRegistry.acquire`（`runs.go:57`）已经是每会话回合槽：它**等待**正在跑的回合结束（尊重调用方 ctx），`release` 在 `defer` 里释放。因此监督器要做的是**复用**它，而不是新增一把锁：

```go
if err := d.Runs.acquire(runCtx, sessionID); err != nil {
    return err // ctx 被取消：说明用户已经走了，本次续跑放弃
}
defer d.Runs.release(sessionID)
```

派生规则：

```go
// 续跑不能挂在请求 ctx 上，否则客户端一刷新回合就死。
base := d.rootCtx                    // daemon 侧根 ctx
runCtx, cancel := context.WithCancel(base)
```

三条纪律：

1. **`acquire` 的等待语义要保留**。不要去加"非阻塞版本"：等待正是"用户 prompt 先跑完、goal 再续"的实现方式。若担心排队时间过长，让监督器在 `acquire` **之前**先看一眼 `active(sessionID)` 与 pending inbox，有活就让位（省一次无意义的等待）。
2. **`errSessionBusy` 不要往外抛给客户端**。它是监督器内部信号；`sessionPrompt` 侧遇到它仍按既有约定返回 409。
3. **`acquire` 之后必须重读 goal**。等锁期间用户可能 pause/clear，也可能 commit 了一次 revert 把 goal entry 删掉（见 5.4）。锁只保证"没有别的回合在跑"，不保证"目标还在"。

### 6.3 回合结束回调

`runTurn` 返回后（而不是在 `PromptText` 内部），调用监督器：

```go
if d.goals != nil {
    d.goals.OnTurnEnd(context.WithoutCancel(ctx), req.SessionID, result)
}
```

**注意顺序**：`idle` entry 必须先写，再调监督器。否则监督器读到的日志缺这条边界，判定与 UI 都会错位。

### 6.4 行为等价验收

P0 的验收标准，一条都不能省：

- `prompt.go` 的 SSE 事件序列不变：`inbox.enqueued → inbox.delivered → execution.started → message.updated → execution.succeeded → (idle entry)`
- 抓真实流对比改造前后的事件类型计数（见 `AGENTS.md` 的 SSE 抓取脚本）
- 前端逐帧采样确认回复仍在增长（流式没被破坏）
- 断连测试：启动一个长回合 → 断开客户端 → 回合仍然完成并落库（这是新能力，P0 的正向证据）

---

## 7. 监督器

包：`internal/goal`。对外只有三个入口：

```go
type Supervisor interface {
    Set(ctx, sessionID string, opts SetOptions) (*GoalState, error)
    OnTurnEnd(ctx, sessionID string, res TurnResult)
    Pause(ctx, sessionID, reason string) error
}
```

### 7.1 `OnTurnEnd` 的判定流程

```
1. 读 goal；不是 active 或 id 不匹配 → 返回
2. 用户插队检查：有排队中的用户消息 → 返回（让位）
3. 失败分类（见 9.4）→ 可能直接 pause/clear
4. 护栏：blocks >= MaxBlocks → pause 并写明原因
         tokensUsed >= budget → append limited，投递一次 wrapup 回合后返回
5. 冻结一次判定：构造 digest → Judge → 解析
6. 写 event entry（blocks/stalls/lastCheck）
7. 按 verdict 分支：
   met        → append snapshot(complete) + 事件
   impossible → append snapshot(limited) + 事件
   needs_user → append snapshot(paused) + 事件
   not_met    → blocks++；写合成续跑消息 entry；异步 runTurn(continue)
```

第 4 步的"wrapup 回合"指：预算耗尽时再给一轮**只能总结、不许开新活**的回合，然后转 `limited`。不要在预算到点的那个回合直接切断，用户会看不到结论。

### 7.2 判定契约

**必须**是严格 JSON，单行或多行都接受，但要能被 `ParseVerdict` 容错解析。

```json
{
  "analysis": "一句话总体判断",
  "checklist": [
    {"text": "test/auth 下全部通过", "status": "met",     "evidence": "go test ./test/auth → ok"},
    {"text": "lint 干净",           "status": "unmet",   "evidence": "golangci-lint 报 2 处"}
  ],
  "verdict": "met | not_met | needs_user | impossible",
  "reason": "给下一轮的指引或给用户的说明",
  "next_step": "verdict=not_met 时的单个具体动作",
  "remaining": ["还有哪几项没做"]
}
```

解析规则（每一条都是防跑偏的）：

| 规则 | 原因 |
|---|---|
| 剥 code fence、前后散文，再找最外层 `{}` | 模型常把 JSON 包在解释里 |
| `status` 只认 `met/unmet/unverified`，其它值按 `unverified` | 防止拼错导致"默认通过" |
| **`verdict=met` 但 checklist 里有任何非 `met` → 降级为 `not_met`** | 最重要的一条，防自相矛盾的通过 |
| 解析失败 → `not_met`，reason 写"判定输出无法解析" | **绝不默认通过** |
| `remaining` 是字符串时按单元素数组处理 | 容错 |

### 7.3 证据 digest（`BuildDigest`）

判定输入**不是**全量 replay。规则：

1. 只取**带当前 goal id 的行**（这就是 `provider.go:118` 的 `Goal` 字段的用途）；当前 goal 之前的历史一律不进。
2. 每次工具调用压缩成一行：`name(args 摘要) → 结果 head/tail`，各 200/400 字符。
3. 单独一节 "Files the turns changed"：从 tool result 的路径与 patch 头提取。
4. 单独一节 "Red flags"：改了测试/CI、出现 `t.Skip(`/`@pytest.mark.skip`/`//nolint`/`exit 0`、跑了 `git checkout --` 之类。
5. **worker 的收尾消息单独一节，标题写死** `claims, not evidence`。
6. 压缩摘要（`compaction` entry）同样标注为 worker 自述。
7. 总预算建议 24 KB（约 6k token）。**超预算时的处理见 7.4。**

### 7.4 失败安全（关键）

超预算时不要简单截断前缀。有两种合法做法，必须选一个并写进代码注释：

**做法 A（推荐）**：从旧往新裁剪，并在 digest 开头插入：

```text
[N earlier steps omitted to fit the reviewer's budget. If the requirement you are
checking may depend on an omitted step, answer "unverified" — never "met".]
```

**做法 B**：判定输入为空时直接返回 `not_met` + `insufficient evidence`。

**绝对禁止**：截断后不告知、或证据缺失时默认 `met`。这是本功能最容易出的安全漏洞。

### 7.5 judge 的 provider 与超时

- 模型解析：`/goal --model` → `config.Goal.Model` → 会话模型（三级回退）。
- 用独立 provider 实例（`llm.NewProvider` + `providerInputFromRow`），**不要复用回合的 `streamProvider`**：两者生命周期与重试策略不同。
- 超时建议 90s，超时按 `not_met` + reason "判定超时" 处理（计入 stalls 而不是 blocks）。
- judge 调用**不计入** goal 的 token 预算（它是监督成本，不是工作成本），但要在 `lastCheck` 里记录，便于事后审计。

---

## 8. 续跑投递

### 8.1 合成消息

续跑不是"让模型自己接着说"，而是一条**带标记的用户消息**：

```go
type TurnMarker struct {
    Kind      string   `json:"kind"`      // kickoff | continue | resume | wrapup
    Index     int      `json:"index,omitempty"`
    Limit     int      `json:"limit,omitempty"`
    Objective string   `json:"objective"`
    Reason    string   `json:"reason,omitempty"`
    Remaining []string `json:"remaining,omitempty"`
}
```

落库时写进 `piagent.UserMessage` 的 `GoalTurn` 字段，同时给消息体加上 `Goal` = 当前 goal id。

**为什么入 log 而不是只走内存**：judge 靠 `Goal` id 筛行（7.3 第 1 条）；UI 靠 `GoalTurn` 折叠；replay 时模型能看到自己之前被要求过什么。

### 8.2 优先级

- 有排队中的用户消息 → **不续跑**，让位。用户永远优先。
- goal 处于 `paused/complete/limited` → 不续跑。
- 续跑回合之间必须有间隔（建议 ≥ 250ms），给取消与插队留窗口。

### 8.3 UI 呈现

- goal 续跑消息**折叠成一行**（例如 `目标继续 · 第 3/8 轮 · 未达成：lint 报错`），不伪装成用户发言。
- goal 状态条显示：`进行中 / 已达成 / 已暂停 / 已达上限`、`blocks/maxBlocks`、`tokensUsed/budget`、`最近判定`（可展开看 reason）。
- 文案必须同时写 `en.ts` 和 `zh.ts`（见根 `AGENTS.md` 的硬要求）。

---

## 9. 护栏

### 9.1 续跑上限

- `MaxBlocks` 默认 **8**。
- **工具调用成功即清零 `blocks`**：用现成的 `piagent.EventToolExecutionEnd` 观测（`prompt.go` 的订阅里已有该事件分支）。
- 语义是"连续没干活的续跑次数"，不是"总轮数"。

### 9.2 无进度与阻塞

两个不同的计数器：

| 计数 | 触发条件 | 结果 |
|---|---|---|
| `blocks` | 续跑次数 | ≥ 8 → `paused`（reason: 连续未推进） |
| `stalls` | 连续 rounds 里 (a) 无工具调用，且 (b) judge 给出的 reason 与上一轮相同 | ≥ 3 → `paused` |

**阻塞的代码强制**：只有当连续 3 轮的 digest "红旗/失败特征"指向**同一处**（同一文件 + 同一错误关键词）时，才允许把状态写到 `paused` 并 reason 注明"重复阻塞"。不接受 worker 自己声明卡住。

### 9.3 预算

- `/goal --tokens 50k`，支持 `k`/`m` 后缀；0 或空 = 不限。
- 计量点：回合结束时取 `piagent.Usage`（已有 `tokensOf(usage)`，`prompt.go:253`）。
- 达标处理：先投递一轮 `wrapup`（只许总结、给下一步），再转 `limited`。

### 9.4 错误分类

这是"谁的锅"分类，直接照抄成熟产品的结论：

| 类别 | 例子 | 动作 |
|---|---|---|
| **用户中断** | 用户按 Stop（`session.interrupt`） | **`paused`**，reason 写"用户中断"。不判定、不计 stall、不续跑 |
| 用户的锅 | 鉴权失效、额度耗尽、磁盘满、无法自动压缩的 context overflow、模型不可用 | **清掉 goal**（`complete` 之外单独记 reason），通知用户"修复后重新 /goal" |
| 可自愈 | 上游 5xx、连接中断 | 不判定，重试（复用现有 `internal/llm/resilient.go` 策略），连续 3 次后 `paused` |
| 会重演 | rate limit、usage limit | 直接 `paused`，写明原因 |
| 无进展 | 用尽一轮但没有任何工具调用 | 走 9.2 的 stalls |

**中断必须能被识别出来**，因为 pi 把 abort 和崩溃都表现成"`PromptText` 正常返回 + 最后一条消息带错误"。仓库里已经有解法：`run.wasAborted()`（`runs.go:143`，注释原话是 pi 吞掉了 run error，只有注册表知道用户按过 Stop）。所以：

- `turnResult` 必须带一个三值 `Outcome`：`succeeded | interrupted | failed`，由 `runTurn` 从 `run.wasAborted()` 与 `state.ErrorMessage` 推导，**不要**让监督器自己去猜。
- 对应 `idle` entry 的 outcome 字段已经区分了 `interrupted`（`prompt.go:504`），可以直接对齐，不要另发明一套词。

注意：**区分"用户的锅"和"可自愈"必须是代码判断**（错误类型 / HTTP 状态），不能交给 judge。

### 9.5 重入与并发

- 监督器内部对每个 session 加 `evaluating` 标志（atomic），判定期间不再触发。
- 提交续跑前重新读一次 goal，比对 `id + status + updatedAt`；用户在判定期间 pause 或 clear，本次结果丢弃（对应 coddy 的 `stillOurs()`）。
- 续跑与用户 prompt 的互斥见 6.2。

### 9.6 工具可见性

- `get_goal` / `update_goal`（如果提供）**只在 `active` 时**出现在 loadout 里。
- 非 active 时从 loadout 移除；`declareToolChanges`（`loop.go:437`）会自动把增删告知模型，无需额外处理。
- 目的：避免无关会话被工具描述诱惑去调用。

### 9.7 重启语义

**重启后一律 `paused`**，reason 写"进程重启"，并在 UI 提示"用 /goal resume 继续"。

不要"静默恢复"：没人看着的自动续跑，代价远高于让用户多点一次。

---

## 10. 命令、API、事件

### 10.1 `/goal` 命令

解析规则（写成表驱动，配单元测试）：

| 输入 | 行为 |
|---|---|
| `/goal <text>` | 设置或替换目标 |
| `/goal` / `/goal status` | 显示状态（objective / status / blocks / tokens / 最近 reason） |
| `/goal pause` | 暂停 |
| `/goal resume` | 恢复（重置 `blocks`，**不重置** token 基线） |
| `/goal clear` | 清除 |
| `/goal clear` 的同义词 | `stop` `off` `reset` `none` `cancel`（与 Claude Code / coddy 保持一致） |
| `--tokens <n>[k\|m]` | 预算 |
| `--model <ref>` | 指定判定模型 |

产品细节（照抄一个真实 bug 的教训）：**目标达成后，模型不应主动指挥用户去执行 `/goal clear`**——达成即自动清除。这句话要写进续跑 prompt。

替换一个未完成的目标时，前端要二次确认。

### 10.2 HTTP 契约

新增三个 op，**从 `api/contract` 手写源头加，再跑生成链路，绝不手改生成物**：

| 方法 | 路径 | operationId |
|---|---|---|
| GET | `/api/session/{sessionID}/goal` | `session.goal.get` |
| PATCH | `/api/session/{sessionID}/goal` | `session.goal.update`（`{"action":"pause\|resume\|clear"}`） |
| DELETE | `/api/session/{sessionID}/goal` | `session.goal.remove` |

设置目标**不新增接口**：走现有 `POST /api/session/{sessionID}/prompt`，文本以 `/goal ` 开头，由 `sessionPrompt` 识别（与 `commands.go` 的既有命令一致）。这样客户端不用为"设目标"学一套新调用。

落地步骤：

1. `api/contract/ops_session.go` 加三个 Op 常量 + Request/Response 类型，按同文件既有写法 `huma.Register(api, SessionGoalGetOp, wrap[...]("session.goal.get", h))`
2. `api/contract/contract.go` 的字段命名遵循既有约定（注意 operationId 派生命名空间：`session.goal.get` → `api().session.goal.get(...)`）
3. 生成契约：`zsh -lic 'cd ui && pnpm generate'`（一条命令跑完 dump-openapi → heyapi → gen-adapter）
4. 实现放 `api/contractimpl/goal.go`

列表/分页类响应**不要** `unwrap: true`，信封必须保留（见根 `AGENTS.md`）。

### 10.3 事件

| 事件 | 时机 | 载荷 |
|---|---|---|
| `session.goal.set` | 设置/替换 | goal 全量 |
| `session.goal.changed` | 每次判定后 | `{goalID, status, blocks, lastCheck}` |
| `session.goal.ended` | 达成/清除/上限 | `{goalID, status, reason}` |

走 `contract.PublishTypedEvent`，前端沿用现有 SSE 订阅方式。

---

## 11. 配置

新增一段，`internal/config/types.go:10` 的 `Config` 里加 `Goal Goal \`yaml:"goal"\``：

```yaml
goal:
  # 判定用的模型；空则跟随会话模型
  model: ""
  # 连续未推进的续跑上限
  max_blocks: 8
  # 判定证据的预算（字符）
  digest_budget: 24000
  # 判定超时（秒）
  judge_timeout: 90
  # 每会话 token 预算默认值；0 表示不限
  token_budget: 0
  # 无进度判定阈值
  max_stalls: 3
```

同步 `internal/config/config.schema.json` 与文档（`docs/` 下的配置说明；注意中英双份）。

---

## 12. 测试策略

| 层 | 测什么 | 怎么测 |
|---|---|---|
| 单元 | `ParseGoalCommand` 全部分支 + 歧义（目标里含 `--model` 字样） | 表驱动，`goal_command_test.go` |
| 单元 | `ParseVerdict` 容错矩阵（fence、散文、单字符串、矛盾清单、坏 JSON） | 表驱动；**必须有一条"矛盾清单 → 降级 not_met"** |
| 单元 | 状态机迁移（active/paused/limited/complete 全对） | 表驱动 |
| 单元 | `BuildDigest` 的预算与裁剪标记、证据归属（只含当前 goal id） | 断言输出含/不含指定字符串 |
| 契约 | 续跑 prompt 与 judge prompt 的关键句 | 断言字符串，防止被人随手改掉（参照 pi-goal 的 `*-contract.test.cjs`） |
| 集成 | 假 judge（返回脚本化 verdict）+ 假 provider：跑 3 轮 → 达成 | 用 `piagent` 的测试替身 |
| 集成 | 断连后回合仍完成（P0 新能力） | 启动回合 → 取消请求 ctx → 断言日志有完整消息与 idle |
| 端到端 | 真后端 + 真浏览器 | 设目标 → 观察 3 轮续跑 → 逐帧采样确认回复在增长 → 判定条更新 |
| 端到端 | 重启后状态为 paused | 杀进程 → 重启 → `GET .../goal` 断言 status |

端到端必须按根 `AGENTS.md` 的验证要求：Go 改动要重编译重启并 `curl /api/info` 200；前端改动要用真浏览器确认；流式/时间线相关**必须**抓 SSE。

---

## 13. 分期与 DoD

| 期 | 内容 | DoD |
|---|---|---|
| **P0** | 抽 `runTurn`、ctx 脱钩（daemon 根 ctx）、回合结束回调 + 三值 `Outcome`；**复用既有 `Runs`，不新增锁** | 行为等价四件套通过（事件序列、逐帧采样、断连完成、全量测试绿）＋ Stop 仍能中断 |
| **P1** | `GoalState` + entry 读写 + 事件 + 三个 API + UI 只读展示 | 能 `curl` 设一个目标（走 prompt），能读到状态；重启后 UI 显示 paused；不能续跑（此时 `OnTurnEnd` 空实现） |
| **P2** | judge + digest + 续跑投递（kernel） | 一个真目标能连续跑 3 轮以上并最终达成；判定输出被正确解析；矛盾清单被降级 |
| **P3** | 护栏全量（上限、stalls、预算、错误分类、工具可见性） | 人为让 judge 一直返回 not_met：8 轮后 paused；预算耗尽走 wrapup 后 limited；用户插话立即让位 |
| **P4** | 只读 verifier 子代理复核；`goal-writer` 技能 | met 判定被第二次复核；技能可在会话里被加载 |

**P0 必须独立提交并可独立回滚。** 它是唯一影响现有路径的改动。

---

## 14. 实施检查清单

按文件列出改动点，实施时逐条勾掉：

- [ ] `api/contractimpl/turn.go`（新）：`runTurn`、`turnRequest`、`turnResult`（含三值 `Outcome`）
- [ ] `api/contractimpl/prompt.go`：`sessionPrompt` 改为薄包装；识别 `/goal` 前缀并转给监督器；回合收尾调 `goals.OnTurnEnd`
- [ ] `api/contractimpl/boot.go`：`Deps` 加 `goals` 与 `rootCtx`（**不加锁**，复用既有 `Runs`）
- [ ] `api/contractimpl/runs.go`：监督器复用 `acquire`/`active`/`wasAborted`；确认无新的并发漏洞
- [ ] `api/contractimpl/goal.go`（新）：三个 handler
- [ ] `api/contract/ops_session.go`：三个 Op + 类型
- [ ] `api/contract/*`：跑生成链路后提交生成物（`ui/openapi.huma.json`、`types.gen.ts`、`sdk.gen.ts`、`routes.gen.ts`）
- [ ] `internal/goal/{types,state,store,command,digest,judge,supervisor}.go`（新）
- [ ] `internal/goal/*_test.go`（新）
- [ ] `internal/llm/provider.go`：接上 `GoalTurn` / `Goal` 的落库与 replay（消除孤儿状态）
- [ ] `internal/tools/builtin.go`：给 `Loadout` 加可选的工具过滤参数（供 verifier 与工具可见性使用）
- [ ] `internal/config/{types,agent}.go`、`config.schema.json`：goal 段
- [ ] `internal/skills/bundled/goal-writer/`：新技能
- [ ] `ui/packages/*`：goal 状态条、折叠消息、i18n（`en.ts` + `zh.ts`）
- [ ] `docs/session-goal.md`：本文档，随实现更新行号

---

## 15. 已知坑（每一条都来自一个真实产品的故障或教训）

1. **先写 `idle` 再判定**。顺序反了，UI 的耗时统计与判定证据都会错位（本仓库 `AGENTS.md` 已记录过"回合边界必须持久化"这个坑）。
2. **delta 转发依赖 `event.Partial`**。P0 抽 `runTurn` 时不要顺手改转发逻辑（`internal/piagent/loop.go` 的既有行为）。
3. **断连即杀死回合**。改造前就是这样；P0 之后的续跑必须走 daemon ctx，否则客户端一刷新就断。
4. **重启不要静默恢复**。两个成熟实现都选了"重启即暂停"。
5. **证据不足必须判负**。任何"没看到问题就算通过"的默认值都是安全漏洞。
6. **block 计数要能被工具调用清零**。否则长任务会在第 8 轮被误杀。
7. **后台任务会让判定时序出错**。本仓库目前没有后台任务工具（`internal/tools/shell/shell.go` 无 background 语义），但一旦引入，必须在判定前检查"是否还有在跑的东西"，否则会重复某成熟产品发布后打补丁的那个故障。
8. **不要把给人看的通知写进模型上下文**。暂停/恢复这类纯 UI 提示不要落成消息 entry。
9. **续跑不是用户说的话**。必须带 marker，UI 折叠；否则用户会以为自己发过那条消息。
10. **契约生成物不要手改**。改 `api/contract` 源头再跑生成链路。

---

## 16. 开放问题（实施前需要拍板）

1. **judge 默认模型**：跟会话模型（省钱，但自评偏差）还是固定一个便宜档（多一次配置成本）。建议：默认跟随，允许 `/goal --model` 覆盖，并在文档里提示"长任务建议指定"。
2. **判定时机**：每回合都判 vs 只在有工具调用的回合判。建议：每回合都判，但 judge 输入里明确"本回合无工具调用"，让判定自己决定是否计 stall。
3. **`limited` 与 `paused` 是否合并**：目前分开，便于 UI 区分"预算用完"和"等你回答"。若嫌状态多，可合并为 `paused` + reason 枚举。
4. **verifier 是否默认开启**：多一次模型调用。建议默认关闭，`config.goal.verify: true` 打开。

---

## 17. 与既有机制的冲突与前提

**这一节在复盘代码与 `TODO.md` 后补写，是实施前必须逐条过一遍的清单。** 每一条要么是"必须先修"，要么是"不要重复造"。

### 17.1 compaction 是假的 —— 最高优先级前提

`TODO.md` #4 与 `docs/session-inbox-gap.md` §5 都记录了同一件事：`sessionCompact` 只往日志追加一条 `compaction` 条目，摘要内容是 `"N messages compacted"`（计数），**上下文并不会变小**；`replayMessages` 仍然重放全部消息。

**为什么这对 goal 是致命的**：goal 的本质是"多回合持续工作"，它天然把会话拉长。没有真压缩，长目标必然撞上下文墙；而按 9.4 的分类，context overflow 属于"用户的锅 → 清掉 goal"。也就是说：**goal 会在自己最擅长的场景里把自己关掉**。

两种处理，建议都做：

1. **排期前置**：真压缩先做（摘要请求 + 按 compaction 重写 replay 窗口）。这是 goal 能不能用于真实长任务的前提。
2. **goal 侧的降级护栏（P2 之前必须有）**：回合结束时若 `usage` 接近模型窗口，不要把 overflow 归为"用户的锅"直接清掉，而是 `paused` + reason"上下文已满，请 /compact 或换新会话"。判据用 `internal/llm/context_overflow.go` 已识别的信号。

### 17.2 `replayLimit` 取的是最早的 2000 条

`prompt.go:39-40` 定义 `replayLimit = 2000`，`replayMessages`（`prompt.go:562`）用 `ListEntries(db, sessionID, "asc", replayLimit)` —— 按 `seq asc` 取**前** 2000 条。超过 2000 个 entry 的会话，**重放会缺尾部（最新消息）**。

**实施前必须先确认这是不是真缺陷**（也可能是别处的补偿逻辑让它在实践中不触发）。如果是，goal 必须先等它修：续跑回合看不到自己上一轮做了什么，判定与护栏全部失真。这一条也解释了为什么 17.1 的修复要与 replay 窗口一起做。

### 17.3 用户中断 = 暂停，不是失败

见 9.4。`run.wasAborted()`（`runs.go:143`）是唯一可靠来源，`turnResult.Outcome` 必须从它推导。

### 17.4 revert 会物理删除 goal entry

见 5.4。`deleteEntriesFrom` 删的是 entry，不是标记；goal 消失时监督器必须当作"没有目标"并停止。

### 17.5 fork 天然不继承 goal（好消息，但要防止被"顺手"改坏）

见 5.4。`sessionFork` 只复制 `message`。这条不要写成"需要实现"，而是"需要写测试守住"。

### 17.6 前端在回合中本地持有消息，服务端看不见

见 3.7。监督器的"让位"只能基于服务端已知信息，因此续跑必须留间隔并在 UI 上显式标记。

### 17.7 `session.background` 契约声明但无实现

`api/contract/ops_session.go:20` 注册了 `SessionBackgroundOp`（"Background blocking session tools"），但 `api/contractimpl` 里**没有对应实现**（全目录 grep 无命中）。这与 `docs/session-inbox-gap.md` 开篇记录的是同一类坑：*契约声明了、后端没实现，调用返回 200 但什么也没发生*。

**两个含义**：

1. 不要依赖它实现"后台让位"——它现在什么都不做。
2. 实施时**不要**因为看到这个 op 就以为有后台任务。9.6 的 `Pending()` 钩子仍然应该恒返回 0。

### 17.8 goal 的续跑消息不要进 inbox 表

`prompt.go:517-524` 在回合收尾把该会话**所有** pending 项整批标成 `delivered`。若 goal 续跑也写 inbox 行，会被这轮结算顺手吞掉，状态与实际不一致。

**设计选择**：续跑只写 `message` entry（带 `GoalTurn` marker）+ 发事件，**不写 `session_inbox`**。它本来就不是用户输入，不该出现在队列面板里。

### 17.9 `Agent.Continue` 已存在 —— 这是唯一需要重新决策的点

`internal/piagent/agent.go:472` 有 `func (a *Agent) Continue(ctx context.Context) error`，配套 `loop.go:98` `AgentLoopContinue` / `loop.go:153` `RunAgentLoopContinue` / `loop.go:188` `validateContinue`。它的语义是**继续同一个 agent**，不重建、不重放。

于是续跑有两条路，本文档默认选了 (a)，但 (b) 值得评估：

| | (a) 每回合重建（本文档默认） | (b) 跨回合保活 agent + `Continue` |
|---|---|---|
| 上下文 | 依赖 `replayMessages`（受 17.1/17.2 影响） | 内存里精确，不受 replay 限制 |
| 成本 | 每轮回放 + loadout 重建 | 省掉这两样 |
| 与现状一致性 | 高：回合仍是一进一出 | **低**：agent 生命周期改归 `Runs`/daemon |
| Stop / interrupt | 现成 | 需重做：agent 不在 handler 里 |
| revert / fork | 天然正确（下回合重新读日志） | 需要显式 `Reset()`（`agent.go:417` 已有） |
| 失败恢复 | 简单：下一轮全新 | 复杂：状态机要处理"脏 agent" |

**建议**：P0/P2 走 (a)，因为它与现有"回合 = 一次请求"的模型同构，风险最低；把 (b) 作为 P4 的性能优化单独评估。**但必须在设计评审时明确记录这个选择**，否则后来者看到 `Continue` 会以为当初漏了。

---

## 附录 A：参照实现对照

这份设计不是凭空来的，取舍都能追溯到具体实现。该表用于评审时质疑设计，**不要求实现者读过这些产品**。

| 维度 | 本设计 | 依据 |
|---|---|---|
| A.1 判定者 | 独立模型（可配），不信 worker 自述 | Claude Code 的 `/goal` 用独立小模型；coddy-agent 用可配模型 + 只读复核；Codex 与 pi-goal 走自评，在多 provider 场景不可靠 |
| A.2 证据 | harness 重建的 digest + 只取当前 goal id 的行 | coddy-agent 的 evidence digest；Claude Code 的"评估器只看 transcript 里摆出来的东西"是弱点，digest 修掉它 |
| A.3 失败安全 | 裁剪必须告知并在证据不足时判负 | Claude Code 的截断提示与 `insufficient evidence` 约定 |
| A.4 状态 | 4 态，无 `blocked`；卡住 = `paused` + 代码强制 | pi-goal 干脆不给模型 pause/blocked 的能力；Codex 允许 `blocked` 但只靠 prompt 约束（不可靠）；本设计取中间：允许表达卡住，但由代码判定 |
| A.5 计数 | `blocks` 兼作回合数与护栏，工具调用清零 | Claude Code 的 8 次连续续跑上限 + 工具调用重置 |
| A.6 驱动 | 回合结束后由监督器重新进入 `runTurn` | pi-goal 在 `agent_end` 排队下一轮；opencode 在 idle hook 注入 |
| A.7 状态存放 | 会话 entry 日志 | pi-goal 用 pi 的 custom session entry；opencode 用插件私有 KV + boot 令牌；coddy 用会话元数据 |
| A.8 重启 | 一律 paused | pi-goal 与 opencode 两个独立实现都这么做 |
| A.9 工具可见性 | 非 active 时隐藏 goal 相关工具 | pi-goal 的 `syncGoalTools` |
| A.10 消息呈现 | 内容即指令，渲染折叠；UI 通知不进上下文 | pi-goal 的 renderer 与 `content` 分离约定 |
| A.11 目标质量 | 提供 `goal-writer` 技能 | pi-goal 的 `pi-goal-writer` 技能；Claude Code 在文档里教用户写可验证条件 |
| A.12 prompt 契约 | 续跑/judge prompt 的断言测试 | pi-goal 的 `continuation-contract.test.cjs` |
| A.13 中断语义 | 用户 Stop = 暂停目标，不计失败/不续跑 | 本仓库 `runs.go:143` 的 `wasAborted`：pi 把 abort 与崩溃表现成同一种返回，只有注册表能区分 |
| A.14 fork 语义 | 目标不跨 fork 继承 | 本仓库 `sessionFork` 只复制 `message` entry；写测试守住，不要"顺手"扩展 |

**不适用的参照**：Codex 的 `update_goal` 自评 + 52 行审计规程——它依赖"单一、强、听话的 worker 模型"，与本项目"异构 provider 网关"的定位冲突。

## 附录 B：术语

| 术语 | 含义 |
|---|---|
| 回合（turn） | 一次 `runTurn` 调用，从用户/合成消息到 `idle` entry 写入 |
| 续跑（continuation） | 监督器发起的、带 `TurnMarker` 的合成回合 |
| digest | 给 judge 的证据摘要，不是全量对话 |
| 判定（check） | 一次 judge 调用及其解析结果 |
| 护栏 | 上限、无进度、预算、错误分类这些不需要模型参与的规则 |
| 让位 | 有用户消息排队时，监督器放弃本次续跑 |
