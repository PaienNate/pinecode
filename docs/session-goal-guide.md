# 会话目标 / Session goals

在会话输入框输入 `/goal 修复购物车总价；原有结算测试保持不变，并用回归测试证明折扣后的总价正确`。状态条显示本会话的目标，点击可查看原因、暂停、继续或清除。输入 `/goal-writer` 可获得撰写可验证目标的帮助。

Use `/goal <objective>` to start a supervised session. Describe an observable outcome and the evidence required. The worker acts; a separate, tool-free model request reviews bounded evidence after each turn. A positive review finishes the goal without requiring `/goal clear`. Completed goals remain visible until dismissed.

| 命令 / Command | 效果 / Effect |
|---|---|
| `/goal`、`/goal status` | 查看状态 / Inspect the current goal. |
| `/goal pause`、`/goal resume` | 暂停或重新开始计数；预算不重置 / Pause or resume without renewing the token budget. |
| `/goal clear` | 清除 / Remove. Aliases: `off`, `stop`, `cancel`, `none`, `reset`. |
| `/goal --replace 新目标` | 明确替换未完成目标 / Explicitly replace an unfinished goal. |
| `/goal --tokens 50k --model providerID/modelID ...` | 设置工作预算和 judge / Override the work-token budget and judge model. |

`data/config.yaml`，根级 `goal`（不是 `agent.goal`） / Root settings:

```yaml
goal:
  model: ""            # 默认跟随会话 / use the session model
  max_blocks: 8        # 连续未推进的续跑 / consecutive continuations without a successful tool
  max_stalls: 3        # 重复的无进展判定 / identical no-progress reviews
  digest_budget: 24000  # 判定输入上限（字节） / evidence budget in bytes
  judge_timeout: 90    # 单次判定秒数 / seconds per review
  token_budget: 0      # 0 不限 / unlimited; excludes review calls
  verify: false        # 再次独立只读复核 / require a second independent evidence review for met
```

Stop 暂停目标；服务重启后不会自动续跑。预算耗尽时只允许一次无工具的总结回合；要获得新预算需明确设置新目标。目标仅在本会话有效，fork 不继承，回退可能移除目标。`GET/PATCH/DELETE /api/session/{sessionID}/goal` 与状态条共享同一状态；变更通过 `session.goal.changed` 广播。

Stop and process restart pause the goal. A spent budget permits one summary-only turn, never a new grant on resume. Forks start without a goal. Rewinding the session can remove the goal along with its log entries. Review failures, limits and pauses are reported in the status reason; a worker's own claim is not completion evidence.
