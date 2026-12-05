# Session Goal：当前分支实施规格

来源：本地 `docs/session-goal` 分支 `eb6269d` 的 `docs/session-goal.md`（特别是 §10、§13、§16）及 `docs/session-goal-handoff.md`。实现基线：`53d10cb`。目标是让用户设置可验证的会话目标；工作回合产生证据，独立 judge 判定是否完成，未完成则在护栏内继续。P1 是可独立验证的里程碑，不是整个功能的终点。

## 与当前执行路径对齐

| `53d10cb` 入口 | 实施约束 |
|---|---|
| `api/contractimpl/admission.go:187,257,287,307`：sessionPrompt、wakePrompts、drivePrompts、claimPrompts | HTTP 只负责 admission；已有 WithoutCancel、后台 worker、会话执行槽和事务式 claim。不得在持槽时二次 acquire，也不能用 `session_inbox` 投递 goal 合成消息。优先消化用户输入。 |
| `api/contractimpl/prompt.go:96,429,447,498,512`：executePrompts、可中断 ctx、aborted 标记、idle 事务、终态事件 | 缺的是可供监督器读取的结果与回合结束接点；先落 idle、发布 execution 终态，再评估。普通 prompt 的流与回执不变。持久化失败不得启动 judge。 |
| `api/contractimpl/runs.go`：interrupt、reach；`interrupt.go:22`：sessionInterrupt | Stop 已原子记录 aborted，取消 provider；resume 参数只影响 inbox 后续投递。两种 interrupt 都不授权 goal 自行恢复；重复 Stop 不重复计数。 |
| `internal/tools/builtin.go:30`：Loadout(env, face)；`api/contractimpl/subagent.go` | Team 已提交。保留现有工具面；可选 verifier 复用子代理能力且不得修改工作区。 |
| `ui/packages/gui-plugins/src/goal/renderer.tsx:78,101,118` | 前两处换为共享 SSE 与生成 REST 客户端；按钮仍走 session.command。保留现有状态机对迟到快照、切换会话的处理。 |

## 方案与非目标

选用 Go 契约 + 会话 entry + 每轮重新进入 worker。插件 RPC 会让 TS 同时拥有 wire schema；跨轮保活 agent 会引入第二份需随 rewind 回退的内存状态；两者均不采用。不建表，不修改 piagent.FinishTurn，不让 fork 继承目标，不实现跨会话 goal chain，不清理与功能无关的 RPC。

## 可验证的行为

1. **命令与状态。** `/goal <目标>` 可由 prompt 前缀或 slash 菜单发起，两个入口使用同一解析器。`status`、`pause`、`resume`、`clear` 和 clear 别名、`--model`、`--tokens` 均有表驱动用例。超过 4000 runes、非法预算和未确认的未完成目标替换不得破坏原状态。resume 重置 rounds，不重置预算基线。
2. **契约。** GET/PATCH/DELETE `/api/session/{sessionID}/goal` 与 command 操作同一投影，按 goal snapshot/event 重建；显式无目标，不伪造空对象。线上仅 `active|paused|complete`，携带 id/objective/rounds/maxRounds/stalls/boot/updatedAt 和可选 reason。写提交后发送 set/changed/ended；changed 的 data 是 `{sessionID, goal}`，clear 时 goal 为 null。
3. **P1 UI 与生命周期。** 真浏览器中由无目标变 active，按钮和其他连接上的变更即时可见；旧快照不能覆盖新事件。进程重启后 active 变 paused 且不启动 worker；fork 无目标；revert 删除 snapshot 后不复活。Stop 不触发判定、失败重试或续跑。
4. **P2 判定与续跑。** 每个相关工作回合结束后，用指定 judge（命令覆盖配置，默认会话模型）读取仅属于当前 goal id 的有界 digest。工具结果与 worker 声明分开；删节有提示，缺证据、坏 JSON、与清单矛盾的 met 都不能通过。脚本化 provider/judge 覆盖至少三轮再完成；合成消息有 GoalTurn 和 goal id，不出现在 inbox，UI 不伪装为用户发言。长会话回放包括最近折叠与尾部。
5. **P3 安全停止。** 单会话至多一轮执行和一次判定；提交前重新核对 id/status/updatedAt。判定或续跑等待时发生 pause/clear/revert/替换，不得落入旧结果；用户输入优先。无有效工作连续 8 次或同一无进展 3 次暂停；成功工具调用按设计重置连续计数。工作 token 耗尽只允许一次总结回合。认证、限流、暂时性故障、上下文溢出与人为中断分开处理，不无限重试。
6. **P4 复核与使用引导。** verifier 默认关闭，标明未复核；开启时 met 必须经独立只读复核方能完成。goal-writer 技能可加载。goal 配置的默认值、schema 与中英文用法一致。

## 验证边界

Go 表驱动测试、SQLite entry 重建与并发测试、可控 provider/judge 的多回合集成、完整 Go 测试及构建；从 `api/contract` 运行 `pnpm generate`，检查前端包类型和插件状态机。真实后端验证 HTTP 正文、SSE 与重启；真实浏览器验证状态条与跨回合流式增长。仅有 HTTP 200、构建成功或 worker 自述均不算通过。
