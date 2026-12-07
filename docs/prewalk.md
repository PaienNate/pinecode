# Prewalk（模型交接）与 Plan Mode

Prewalk 是一次性的会话内模型交接机制：强模型先完成调查与规划，在计划定型并进入实现阶段的那一刻，把同一条会话平滑交给更便宜/更快的模型继续执行。上下文原样继承，不开新会话，便宜模型无需重新推导强模型已经读过的信息。

## 配置

在配置文件的 `agent.prewalk` 与 `agent.plan_mode` 节配置（也可在工作台「设置 → 模型交接」页面直接编辑）：

```yaml
agent:
  prewalk:
    enabled: false          # 新会话无条件武装
    from: ""                # 规划模型（用于 /prewalk restart 与 auto: escalate）；空则回退默认模型
    into: ""                # 交接目标（provider/model，支持 #variant 或 :level 及逗号分隔备选）
    auto: off               # off | suggest | on | escalate
    auto_target: ""         # 自动模式交接目标；空则沿用 into；escalate 下支持 "@initial" 交回起始模型
    threshold: 0.70         # auto 武装概率阈值
    escalate_timeout_ms: 1000 # escalate 模式下前置裁判超时（毫秒）
    judge_timeout: 4        # 普通 auto 模式下裁判超时（秒）
    judge_url: ""           # 原生裁判 API 根地址（System One /v1/systemone）
    judge_model: ""         # 裁判模型 ID
    judge_key: ""           # 裁判 Bearer 密钥

  plan_mode:
    enabled: false          # 新会话启动为只读规划模式，需调用 propose 批准后方可改动工作区
    yolo: false             # plan-yolo：批准计划后自动交接给 prewalk.into 模型执行
    autosave: false         # 批准计划时自动保存一份到工作区
    autosave_dir: ""        # 自动保存目录（支持 ~ / 绝对 / 相对 cwd）；默认 <cwd>/.pinecode/plans
```

## 交接触发条件

1. **计划门（Gate）**：会话启用 `todowrite` 工具时，必须先有一次成功的 `todowrite` 调用开门；没有 `todowrite` 时门默认打开。
2. **动作触发（Action）**：在包含第一个 `edit` / `write` / `apply_patch` 工具结果的已完成回合边界触发交接（不要求该次工具调用成功，失败的编辑同样意味着模型已从思考进入动手）。
3. **一次性 & 持久化**：交接与模型切换在同一数据库事务中落库；交接完成后立即解除武装，向接手模型注入自检清单（Consistency / Scope / Verification）。
4. **Noop 检测**：若目标与当前模型及有效思考等级完全相同，自动解除而不切换；同模型降低思考等级（如 `high` → `low` / `off`）仍视为合法交接。
5. **人工选择优先**：任何手动的模型或思考等级（variant）切换都会立即解除待交接并接管会话归属。

## 斜杠命令

无需重启即可在会话中控制 prewalk：

- `/prewalk [into]`：武装一次从当前模型到 `into`（默认 `prewalk.into`）的交接。
- `/prewalk restart [from] [into]`：切换回规划模型 `from`（默认 `prewalk.from`）并重新武装到 `into`。若当前已武装不同目标，先拒绝而不改动模型。
- `/prewalk off`：取消当前会话的待交接并抑制本会话的 auto-prewalk（直到新会话），不改当前模型与全局配置；幂等。

## 启动标志

服务进程支持三个启动期覆盖标志（仅作用于首个启动会话，新会话恢复读取配置）：

| 标志 | 行为 |
|---|---|
| `--prewalk` | 为启动会话武装配置中的 `prewalk.into` |
| `--no-prewalk` | 禁用启动会话的 prewalk 与 auto-prewalk |
| `--prewalk-into <model>` | 为启动会话武装指定目标模型（支持逗号分隔备选，自动跳过禁用供应商） |

`--no-prewalk` 不能与 `--prewalk` 或 `--prewalk-into` 组合使用。

## Auto-prewalk（按任务判定）

原生裁判接口返回校准过的概率，按任务作用域运行：

- `off`：不判定（上一个任务触发的自动交接仍会在下一个任务开始时交回原模型）。
- `suggest`：判定并通过 `session.prewalk.decision` 报告路由与概率（不武装）；若配置了 `from`，同时预览 `escalate` 会选用的规划模型。
- `on`：确信（概率 ≥ `threshold`）时为本任务武装自动交接；下一任务开始时自动恢复到原模型与思考等级（除非用户手动切过模型）。
- `escalate`：确信时先将任务切换到 `prewalk.from` 规划，再从规划模型交接到 `auto_target`（`@initial` 表示交回任务起始模型与思考等级）。

裁判调用 fail-open（缺配置、报错、超时均不影响主回合），用量记入 `statistics` 的 `prewalk-judge` 来源。

## Plan Mode 与 Plan-Yolo

- 启用 `plan_mode.enabled` 后，会话以只读模式启动，只能写 `local://<slug>-plan.md`，并通过 `propose` 工具提交批准；非 plan 模式下 `propose` 不进入工具列表。
- 进入 plan mode 前保存原工具面，批准后原样恢复完整工具面（移除 `propose`）。
- 启用 `plan_mode.yolo` 时，批准计划与切换至 `prewalk.into` 模型在同一事务中提交，并向接手模型注入计划交接提示（指明 `local://<slug>-plan.md` 与已恢复的工具权限）。
- 启用 `plan_mode.autosave` 时，批准后自动将计划以 `<SLUG>_PLAN.md` 独占写入 `<cwd>/.pinecode/plans`（或 `autosave_dir`），冲突自动加 `-1`、`-2` 后缀。

## 事件

- `session.prewalk.armed`：交接已武装（附目标模型与来源）
- `session.prewalk.disarmed`：交接已解除（原因：`fired` / `manual_selection` / `command_off` / `noop` / `new_session`）
- `session.prewalk.decision`：auto 裁判决策结果
- `session.model.selected`：交接或恢复落库后的模型切换事件（带 `prewalk: true`）
