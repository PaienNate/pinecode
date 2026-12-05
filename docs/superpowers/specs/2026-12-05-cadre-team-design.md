# 干部梯队（Cadre Team）设计

日期：2026-12-05
状态：待批准

## 1. 用户可见结果

一个会话可以由一个**干部梯队**驱动，而不是单个模型。一个梯队是两个**组**：

- **领导班子**（leadership）：一把手（lead，强模型），M1 加副职。规划、分活、审查。
- **干部成员**（staff）：便宜/本地/短上下文模型，一次性派活，干完即销毁，只回一个短结果信封。

三条硬规则：

- **工具分配由代码锁死**，不进配置。领导班子拿不到 `write`/`edit`/`apply_patch`/`mkdir`/`mv`/`rm`/`rmdir`/`touch`——不是"默认关"，而是**候选里没有**。"不给它一把直接改文件的工具"就是这套设计表达身份的方式。
- **`shell` 保留**给领导班子，用途由提示词明文限定为"紧急时自己撸袖子"：跑只读检查、亲手验证 worker 的结论、实在没人能派时的最小动作。这是有意的取舍——`shell` 本来就能写文件，我们不假装拦得住；要拦的是更常见的那件事：**顺手就把活干了**。
- **换班子由人决定**。程序不自动接任、不做梯队排序。一把手额度用光或卡住时，人在会话头点一下换一个梯队，下一个一把手**继承全部既有对话**继续。这和现实一致：换将不是系统判断"他不行了"，是人做的组织动作。

知悉范围（**技能**、**MCP 工具**）按组配置，组内共用。工具面不在此列——它不可配。

MCP **默认一个都不并入领导班子**；要用的工具由人显式指定到**工具级**（`server/tool`，或 `server/*` 整台），例如只给 JetBrains 的只读辅助、或者记忆插件。默认关掉不是怕它写文件，而是**未知的工具面就是未知的污染源**。

## 2. 验收标准

1. 配置 `agent.teams` 后，`GET /api/team` 返回两个组、各自的模型、`scope{skills,mcp}`，以及每项净值上下文与单价。
2. 领导班子会话的工具面**逐项等于**代码里的 `leaderTools` 常量（`read glob grep list skill webfetch shell subagent`），且不含任何直接写工具；干部成员会话的工具面逐项等于 `staffTools`。
3. 技能与 MCP 按组生效：`scope.skills` 为空 → 该组技能目录为空；领导班子未显式列出的 MCP 工具**一个都不出现**；`scope.mcp` 写成 `server/tool` 时只有那一个工具进 loadout，写成 `server/*` 时该服务器的工具全进、别的服务器一概不进。
4. 一把手调用 `subagent{agent, description, prompt}` 后：产生一个有 `parentID` 的子会话，工具结果 metadata 带 `sessionID`（对齐现有前端渲染器），结果是结构化信封且**正文不超过 400 token**（超出由系统截断并附 transcript 指针）。
5. 子会话的转录不进一把手上下文：一把手下一回合的历史里只出现信封，不出现 worker 的工具往返。
6. 人在会话里切换梯队后，会话的 `team` 与 `model` 同一事务更新（`agent` 不动：梯队没有对应的 agents 条目），时间线出现一条 `session.team.changed`，下一个回合由新一把手接手并且能看到全部历史。
7. 未配置任何梯队时，行为与今天完全一致（单模型、全工具面、全部技能与 MCP 可见）。
8. 角色块按**短实新**写：`leader.md` 与 `worker.md` 里不出现禁用词（`务必`、`非常重要`、`请确保`、`尽可能`、`一般来说`），成员信封的每个字段都是单行。

## 3. 约束与兼容

- `api/contract` 是唯一权威：新增 `ops_team.go`，改完跑 `cd ui && pnpm generate`。
- 梯队是 **server 作用域**配置（引用 provider/model/MCP/skill），存 `data/config.yaml` 的 `agent:` 段。
- 会话行新增 `team` 列；交接时与 `model` 同一事务写。`agent` 列不动：梯队不是 `agents` 里的一条。
- 界面文案必须同时进 `en.ts` 与 `zh.ts`。
- `internal/prompts` 原本**未接线**（`prompts.Render` 调用点为零）。本设计接的是角色块这条路：`agent.SystemPrompt` 用 `prompts.RoleSource` + `prompts.RenderSource` 产出座位提示；**普通会话继续走 `systemPromptFor`**，逐字节不变——把它们也搬到模板上是另一场改动，不在本批，因为它会改变今天每个会话的提示词。
- `models[].toolset` 这个字段与本设计无关（模型级工具面），M0 不动它。

## 4. 方案取舍

### 方案 A：一把手是普通会话，工具面由代码常量裁剪（选定）

- 优点：复用 `piagent` loop / 工具适配 / 权限层；前端 `subagent` 渲染器、`SubagentBar`、活动胶囊全部现成；工具面写死在代码里，弱配置改不坏。
- 缺点：用户不能自定义工具面。这是**故意的**：可配置的工具面意味着"某一刻领导班子拿到了 write"，那时候整套设计的身份表达就废了。

### 方案 B：工具面放进配置（否决）

- 否决理由：安全边界一旦可配就等于没有。而且配置项的默认值、继承、覆盖会让设置页长出一堆没人懂的开关（上一轮正是这么翻车的）。

### 方案 C：自动接任（否决）

- 否决理由：换班子是组织决定，不是系统判断。自动接任要判定"额度耗尽/认证失败/限流"三类的边界、要写回三列、要处理"已产出字节不重答"——成本高，收益是省一次点击，而且判错了用户还不知道。

## 5. 数据形态

```yaml
agent:
  teams:
    - name: feature-crew
      leadership:
        lead: { model: zc/claude-opus-5.5 }
        # M1: deputies: [{ model: ... }]
        scope:
          skills: [rpa-feat]
          mcp: [jetbrains/list_files, memory/*]     # 工具级；默认空 = 一个都不并入
      staff:
        members:
          - { model: local/qwen3-flash }
          - { model: deepseek/deepseek-flash }
        scope:
          skills: []
          mcp: [github/create_pull_request]
```

工具面不在这里。它在 `internal/agent/toolsets.go` 里：

```go
// leaderTools 是一把手能看到的全部工具。直接写文件的工具不在其中，
// 这是代码保证，不是配置默认值。shell 留着，用途由提示词限定为紧急时自己上手。
var leaderTools = []string{"read", "glob", "grep", "list", "skill", "webfetch", "shell", "subagent"}

// staffTools 是一次性成员的工具面：能读能写能跑，但没有 subagent（防递归）
// 也没有 question（无人值守，问了没人答）。
var staffTools = []string{"read", "glob", "grep", "list", "write", "edit", "apply_patch",
    "mkdir", "mv", "rm", "rmdir", "touch", "shell", "skill", "webfetch"}
```

列表顺序即提示词里的顺序，测试按项比对。MCP 动态工具**不进这两个常量**：两组各自只能通过 `scope.mcp` 拿到人显式列出的工具。

**MCP 白名单的匹配方式有一个硬约束**：`internal/mcp/name.go` 把 `server/tool` 合成为 `server_tool`（超长时带哈希尾巴），而代码里明文规定"没有人把这个名字解析回来"。所以白名单必须在**合成之前**按 `ToolInfo{Server, Name}` 这一对匹配，不能拿合成后的工具名做前缀判断——否则别名和哈希后缀都会绕开它。

**净值预算与单价不配置，全部从模型目录算**：`max_context_tokens` 或 provider 上报的 `context_window`，减去系统提示、工具 schema、输出预留；单价来自 `internal/llm/models/prices.json`。

## 6. 提示词：三层组合

```
角色块 (leader.md / worker.md)  +  模式模板 (agent.md, 或 RenderSource)  +  梯队档案 (生成)
```

| 层 | 内容 | 来源 |
|---|---|---|
| 角色块 | 一把手怎么带队 / 成员怎么交活 | 内嵌默认，`prompts.dir` 可覆盖 |
| 模式模板 | 领导班子复用 `agent.md`；干部成员用 `RenderSource` 走自己的短模板 | 现有 `internal/prompts` |
| 梯队档案 | 成员清单 + 净值窗口 + 单价 → `{{.Subagents}}` | 代码生成 |

**两边目标相反，因此不共用片段**：一把手窗宽，告诉它怎么协调；成员吃的是小窗口，每多一句都是浪费。

一把手提示里关于 `shell` 的那一段是这套设计**唯一的软约束**，措辞必须具体（"只读检查 / 亲手验证结论 / 没人能派时的最小动作"三档），不能写成"尽量少用"之类的程度词——模糊的禁令，强模型和弱模型都会读成许可。

### 文风：短、实、新

三个角色块（`leader.md`、`worker.md`）和派活/汇报的措辞一律按 **短、实、新** 写，反对**长、空、假**：

- **短**：一句话说一件事，一段不超三句。能删的字就删。
- **实**：用具体的东西（命令、路径、字段名、退出码）代替形容词；不写没有判据的话。
- **新**：说清这一步解决了什么问题，不复述背景、不写客套。

禁用词：`务必`、`非常重要`、`请确保`、`尽可能`、`一般来说`。它们是噪音而不是要求——强模型会把它们读成可选项，弱模型会读成背景板。

这条文风落在三处，都是可测的：角色块文本本身；派活信封（`subagent` 的 `prompt`）；成员汇报（信封五字段，逐字段单行、无 diff、无日志）。

**认知边界**：成员不知道梯队，不知道别的成员，不知道用户，不知道整体计划——只知道这一件事。这既是提示词设计，也是"耗材"的实现。

**缓存约束**（`internal/prompts/loader.go` 的 `RendersVolatile` 就是为此存在）：系统提示每回合冻结。编制档案（谁、多大窗口、单价）会话内稳定 → 进系统提示；"这一轮花了多少"每回合变 → 只能进信封（`budget.used`），一把手自己记账。

## 7. 结果信封

worker → 一把手，五字段，正文 ≤ 400 token：

```json
{
  "status": "ok | failed | blocked",
  "did": "一句话",
  "files": ["internal/x/y.go"],
  "checks": [{"cmd": "go build ./...", "exit": 0}],
  "blocked": "仅 failed/blocked，一句话"
}
```

diff 与日志不进信封：一把手要看就自己读（主动索取，成本可预期）。

## 8. 风险

- **工具面回归**：少给一个工具无人受伤，多给一个（尤其 `shell`）整套设计失效。测试必须把 `leaderTools` **逐项列死**。
- **信封 token 计数不准**：Go 侧无分词器，400 token 只能按字节保守估。`status` 与 transcript 指针永不能被截掉。
- **手动切换的一致性**：`team`/`model`/`agent` 三列必须同一事务。漏一列 = "刷新前正常、刷新后回到旧一把手"。
- **子会话泄漏进父上下文**：`replayMessages` 只回放 `Type=="message"`；有人给子会话消息改类型，worker 往返就会渗进一把手历史。
- **切换时的在跑 worker**：人头点切换时若有 worker 在跑，要么等它结束并把结果记进上下文，要么取消并在时间线留痕；不能静默丢弃，否则新一把手会在改了一半的工作区上开工。
