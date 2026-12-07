# prewalk（模型交接）设计

日期：2026-12-07
状态：已实现（用户文档见 `docs/prewalk.md`）

参考实现：`/tmp/oh-my-pi`（TS，`packages/coding-agent/src/session/prewalk.ts` 及其文档 `docs/prewalk.md`）。照语义抄，不照架构抄。

## 1. 用户可见结果

一个会话可以在**「计划定了、开始动手」**的那一刻把模型换掉：从贵的换成便宜的，换一次，换完自己解除。上下文不新开、不重来。

- **交接**：在含第一个 `edit`/`write` 结果的**已完成回合边界**上换模型，之后强模型离场。这条是自动的——人点不了，因为只有 loop 知道回合边界。
- **武装**（要不要交、交给谁）：四条路径——配置常开、启动标志、动作型斜杠命令、按任务的裁判。
- **裁判**：一次独立的模型调用，把新的用户任务判成 `prewalk` / `primary` / `direct` 三选一；只有 `prewalk` 且概率 ≥ 阈值才武装。它是**建议者**，不换模型、不写文件。
- **设置页**：新增一节，配置开关、目标、裁判，并显示目标模型的净值窗口与单价。

不做：子代理 prewalk。梯队成员就是子代理，等梯队那边定型再一起做。

## 2. 验收标准

1. 配置 `agent.prewalk` 后新会话武装；`GET /api/prewalk/settings` 返回开关、目标、裁判设置，以及目标的净值窗口与单价。
2. 武装后第一回合注入计划 nudge（第 6 节 a）。
3. 会话有 `todowrite` 时，一次成功的 `todowrite` 调用开门；无 `todowrite` 时门一开始就是开的。
4. 含第一个 `edit`/`write` 结果的回合结束时换模型，并在该回合落库**之后**；发 `session.model.selected`，时间线出现一条。
5. 换完自行解除：同一会话的第二个 `edit` 不再换。
6. 交接落库，`resume`/`--restore` 继续在目标上，且**不重新武装**。
7. 任何手动的模型或思考等级选择**取消**待交接。
8. 目标比当前**贵**、或窗口**小于**当前 → 保存设置时给出警告（不拒绝）。
9. 裁判三档：`suggest` 只报告不动手；`on` 确信才武装；`off` 不判定。裁判缺失/报错/超时一律 fail-open。
10. 未配置 `agent.prewalk` 时，行为与今天逐字节一致。
11. 交接不改变工具面（一把手语境下也不改），只改模型与思考等级。

## 3. 约束与兼容

- **前置（批次 0）**：`api/contractimpl/prompt.go:435` 的 `StreamFn` resolver 现在把 `ModelRef` 丢掉、返回固定的 `streamProvider`。不修，换模型只换名字，baseURL/凭据/wire API/推理设置全是旧的。
- **前置（批次 0）**：`modelID` 在 prompt 开头冻结（`prompt.go:128`），下游 `statistics.Begin`（142）、`contextWindow`（147）、compaction 的模型都吃它。交接后必须跟着走，否则 compaction 按错的窗口算阈值。
- 交接**必须**落在回合边界且在该回合落库之后。落在两个回合之间会让"已产出字节"与模型归属对不上。
- 交接**不新开会话**，上下文原样继承。
- **不压缩、不检查窗口**（照抄参考实现）：目标装不下就会触发 compaction，这是接受的行为。代价由第 8 条验收的警告承担。
- 模型与思考等级一起交接；只换模型不换等级也是一次合法交接（等级取目标的默认）。
- `commands.go` 的命令是**提示词模板**，而 `/prewalk` 是**状态变更**。要新开一条动作型命令路径（前端 composer 已有 `/model` 这类本地命令的先例）。
- 模型面提示词用**英文**（与 `leader.md`、`worker.md`、工具描述一致）；界面文案同时进 `en.ts` 与 `zh.ts`。
- `api/contract` 是唯一权威：新增 `ops_prewalk.go`，改完跑 `cd ui && pnpm generate`。

## 4. 方案取舍

### 4.1 只做原生裁判，不做 text 桥（选定）

参考实现有两类裁判：**原生**（provider 的分类接口，返回校准过的概率）和**text**（把问题渲染成提示词交给普通聊天模型）。它自己的代码写着两者**不互换**：

> a prompted model never stands in for a failed native judgment, whose calibrated probabilities it cannot reproduce.

所以「阈值 0.70」只对原生有意义。做 text 桥等于再养一套阈值，收益是覆盖没有原生裁判的部署。

- **选定**：只做原生。阈值照抄 0.70，但**做成可配**，并且先跑 `suggest` 观察。
- 否决 text 桥的理由：两套阈值意味着两套行为，`auto` 的语义会随部署漂移。等有人真要再说。
- 原生裁判不是 SDK，是**HTTP 线协议**（`packages/ai/src/judgment/native.ts`）。七个方言共用一个请求体 `{state, questions}` → `{answers, usage}`；`typesafe` 是基准，其余是同一个 body 换 URL 或做双向翻译。问题类型四种，`auto-prewalk` 只用 `noul`（是/否的概率）。

### 4.2 目标选择比参考实现严（选定）

参考实现**零价格意识**：`prewalk.ts` 里搜 `price`/`cost`/`window` 零命中，目标默认是个角色别名 `@smol`，「便宜」由用户声明。我们不做角色系统，且 `internal/llm/models/prices.json` + `LookupPrice` 是现成的。

- **选定**：`prewalk.into` 直接写 `models[].model`；保存时校验目标解析得开、有凭据、**不比自己贵**、窗口够用，不满足给警告。
- 不拒绝的理由：用户可能故意往贵的方向交（例如要更强模型收尾）。

### 4.3 触发点照抄（选定）

`todo` 门 + 第一个 `edit`/`write`。普通会话有这两个工具，不需要重定义。

### 4.4 不做子代理 prewalk（选定）

梯队成员就是子代理，等梯队定型。

### 4.5 plan-yolo（已实现）

依赖 `local://` 会话本地 scheme 与 plan mode（只读规划、`propose` 批准、工具面保存/恢复、计划自动保存与交接提示词），见批次 4、5 及 `docs/prewalk.md`。

## 5. 数据形态

```yaml
agent:
  prewalk:
    enabled: false          # 新会话无条件武装
    into: ""                # 目标，models[].model；空 = 不武装
    auto: off               # off | suggest | on
    threshold: 0.70         # 仅 auto != off 时读
    judge_timeout: 4        # 秒；裁判总预算
    judge: ""               # 裁判模型，models[].model；空 = 用 judge 默认
```

落库：复用 `model.SessionModel`。交接写一行会话本地模型变更（角色标记 `prewalk`），`resume` 读它决定是否已经消耗过这次交接。

事件：

| 事件 | 时机 |
|---|---|
| `session.model.selected` | 交接完成（复用现有事件，客户端已有渲染） |
| `session.prewalk.armed` / `.disarmed` | 武装 / 解除，供时间线与调试 |
| `session.prewalk.decision` | 仅 `suggest`，带路由与概率 |

裁判的用量记进现有 statistics，`Source` 写 `prewalk-judge`。

## 6. 提示词

三段，英文，与 `internal/prompts` 的既有风格一致。

**a. 计划 nudge**（武装后第一回合，发给当前模型）——抄参考实现：

> STOP: In NEXT reply, before further exploration, write complete plan. Enough known; do not defer.
>
> Plan first; explicit, comprehensive; reference for remainder: remaining execution-order steps with exact files, symbols, commands, checks; risks and edge cases with the command that verifies each; what is already done, brief.
>
> Then, same reply and only after complete plan, use the todo tool to capture 5–9 items: one per MEANINGFUL step; each concrete target + verification.
>
> Checkpoint, not final answer: after todo list, continue task; do not stop on plan alone.

**b. 继续 nudge**（计划写完但模型想停）：

> Continue task now; do not end turn here.

**c. 交接后清单**（发给**接手方**，因为它没人审）：

> Before task complete, verify:
> - Consistency: if a pattern, signature, or check changed in one place, grep every other call site or duplicate copy needing the identical change.
> - Scope: if the diff exceeds the minimal issue-resolving change, confirm behavior unchanged outside the reported issue.
> - Verification: run the issue's full test module or file, not only the expected-to-flip test.
>
> Do not claim task complete until all three checks are done.

**裁判提示词**（`noul` 问题）：state 是任务文本（追问时附上一条请求与上一句回复），instructions 定义三条路由，criteria 给出各自的判据与偏向：

| 路由 | 判据 |
|---|---|
| `prewalk` | 难的部分在前；方案定了之后剩下的实现与验证是有界的 |
| `primary` | 实现/调试/**验证**阶段仍然需要强推理，第一处 edit 就交接太早 |
| `direct` | 没有值得交接的前置阶段 |

偏向写死：拿不准选 `primary`，小任务选 `direct`。**错交比漏交代价大。**

## 7. 风险

- **批次 0 在热路径上**：`piagentcoddy.NewStreamFn` 同时被 `prompt.go` 与 `subagent.go` 用，resolver 一改，每个会话都走新代码。好处是梯队将来白捡。
- **compaction 窗口错位**：交接后目标窗口更小的话，阈值必须按目标算。这是批次 0 的一半内容，漏了会表现为"交接后莫名压缩"。
- **交接粘住**：配置式武装是一次性的，交错了就留在那儿。第 8 条验收的警告是唯一防线。
- **阈值未校准**：0.70 来自参考实现的裁判模型。我们若换了裁判后端，`suggest` 必须先跑一段，别直接开 `on`。
- **时间线归属**：交接发生在回合边界，客户端必须把 `session.model.selected` 记在该回合**之后**，否则同一回合会显示成两个模型。
- **动作型命令是新路径**：`commands.go` 现在只认提示词模板。`/prewalk` 走错路会变成"发了一段文本给模型"。

## 8. 批次

| 批次 | 内容 | 独立验证 |
|---|---|---|
| 0 | `StreamFn` resolver 按 `ModelRef` 真解析（带缓存）+ `modelID`/`contextWindow`/compaction 模型跟着走 | 一个跨 provider 的手动换模型测试：断言 provider 的 baseURL 与凭据真的换了 |
| 1 | 裁判的 System One 客户端：线协议、schema、凭据、超时、fail-open | 打真接口，不依赖任何上层 |
| 2 | prewalk 本体：配置、协调器、三段提示词、落库、`/prewalk` 命令 | 抓 SSE 看交接是否落在回合边界；跑完 1–11 条验收 |
| 3 | 设置页一节 + `en`/`zh` 文案 | 浏览器操作，GET 回读 |
| 4 | `local://` 会话本地 scheme，然后 plan mode 移植（566 行 helper + 约 10 个提示词 + `propose`） | `local://` 先独立验证：`read`/`write`/`edit` 当正常路径 |
| 5 | plan-yolo：plan mode + 自动交接 | 依赖 2 和 4 |

批次 0 是全部批次的前置，先做。
