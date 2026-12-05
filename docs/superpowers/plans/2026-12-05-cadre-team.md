# 干部梯队（Cadre Team）实施计划 · M0

日期：2026-12-05
Spec：`docs/superpowers/specs/2026-12-05-cadre-team-design.md`
范围：M0。副职与交叉审查、findings 面板、worker 并行、自动接任**都不做**。

## 测试与验证约定

```bash
# Go（/usr/local/go/bin 不在默认 PATH，见 AGENTS.md）
zsh -lic 'cd /home/pinenut/GolandProjects/pinecode && PATH=/usr/local/go/bin:$PATH go test <pkg>'

# UI 类型检查（bash 下 node 是 v18，必须 zsh）
zsh -lic 'cd /home/pinenut/GolandProjects/pinecode/ui/packages/app && ./node_modules/.bin/tsc --noEmit'

# 契约生成链
zsh -lic 'cd /home/pinenut/GolandProjects/pinecode/ui && pnpm generate'
```

---

## 已确认的前提（写代码前不要重新发明）

| 事实 | 位置 |
|---|---|
| 子会话地基已就绪：`ParentID` 列、`session.create` 接受 `body.parentID`、列表可按 parent 过滤 | `model/session.go:27`、`api/contractimpl/session.go:97`、`service/session/session.go:70` |
| 前端已有 `subagent` 渲染器：读 `input().agent`/`input().description`、`metadata().sessionID`、按 `parentID` 兜底找回子会话 | `session-ui/src/tools/tool-renderer.tsx:2009` |
| 压缩已实现并接线（自动/手动/溢出三条），`RecoverOverflow` 与 `WorthFolding` 现成 | `internal/agent/{compact,context,cut,evict}.go`、TODO #4「已完成」 |
| `internal/prompts` 未接线：`prompts.Render` 调用点为零，`{{.Subagents}}`/`{{.SubagentRole}}` 是死字段；当前系统提示是手拼串 | `internal/prompts/loader.go`、`api/contractimpl/prompt.go:47` |
| MCP 是真实现，工具从这一行并入 loadout | `internal/tools/builtin.go:69` |
| 工具真名：`read glob grep list write edit apply_patch mkdir mv rm rmdir touch shell skill question todowrite webfetch` | `internal/tools/**` |

---

## T0 · 接线 `internal/prompts` 与两个角色块

- **行为**：系统提示改由 `prompts.Render` / `prompts.RenderSource` 产出，不再手拼字符串。新增两个内嵌默认角色块 `leader.md`、`worker.md`（`prompts.dir` 可覆盖）。领导班子用 `Render("agent")` + 角色块；干部成员用 `RenderSource("worker", ...)`，**不走** mode 模板。填充 `{{.Subagents}}`（梯队档案）与 `{{.SubagentRole}}`（角色块）。
- **文风**：两个角色块与派活句式一律按**短、实、新**写，反对**长、空、假**；禁用 `务必`、`非常重要`、`请确保`、`尽可能`、`一般来说`。一句话说一件事，用命令、路径、退出码代替形容词。
- **普通会话不动**：`systemPromptFor` 保持原样，`agent.SystemPrompt` 在 `Role==""` 时原样返回 `Base`。逐字节回归守住这条。
- **冻结约束**：系统提示里只放会话内稳定的内容。**不得**渲染 `{{.UTCNow}}`、`{{.TodoList}}` 或任何实时预算余额，否则 prompt cache 每回合全废（`loader.go` 的 `RendersVolatile` 就是为此存在）。
- **文件边界**：`internal/prompts/{leader.md,worker.md}`（新）、`internal/agent/prompt.go`（新，组装三层）、`api/contractimpl/prompt.go`（改调组装函数）。
- **测试**：`internal/agent/prompt_test.go`——普通会话渲染结果与改造前**逐字节一致**（回归守住）；领导班子提示含角色块与成员档案、不含写工具名；成员提示不含梯队/其他成员/用户信息；两者都不含时钟与 todo。
- **验证**：`go test ./internal/agent/... ./internal/prompts/...`
- **依赖**：无。

## T1 · 代码锁死的两组工具面

- **行为**：`internal/agent/toolsets.go` 里两个常量 `leaderTools` / `staffTools`（spec §5）。`tools.Loadout` 增加工具名集合入参，只返回集合内的工具；集合为空保持今天的全量行为（普通会话不受影响）。`leaderTools` **不含任何直接写工具，但保留 `shell`**（紧急时自己上手，用途写进提示词）。MCP 动态工具不来自这两张表，一律由 T2 的 `scope.mcp` 决定——领导班子默认一个都不并入。
- **文件边界**：`internal/agent/toolsets.go`（新）、`internal/tools/builtin.go`（`Loadout(env, names)`）、`api/contractimpl/prompt.go`（按角色传集合）。
- **测试**：`internal/agent/toolsets_test.go`——`leaderTools` **逐项列死**（顺序也比）、不含任何直接写工具、含 `shell`；`staffTools` 不含 `subagent` 与 `question`；`internal/tools/builtin_test.go`——空集合 = 全量、`leader` 集合过滤后数量与内容正确。
- **验证**：`go test ./internal/agent/... ./internal/tools/...`
- **依赖**：无。可与 T0 并行（不同文件）。

## T2 · 技能与 MCP 的按组过滤

- **行为**：`scope.skills` 决定该组能加载的 Skill（空 = 无）；`scope.mcp` 决定可选用的 MCP 工具，**工具级**：`server/tool` 只放那一个，`server/*` 放该服务器全部，空 = 一个都不放。匹配发生在**合成之前**：按 `ToolInfo{Server, Name}` 这一对比较，绝不拿合成后的 `server_tool` 名字做前缀判断（`name.go` 明文规定没人把名字解析回来，超长还会加哈希尾巴）。两组用同一套机制；领导班子默认空。
- **文件边界**：`internal/skills/*`（新增按名字集合过滤的入口，复用现有 `Filter`）、`internal/mcp/adapter.go:42`（`Tools()` 接受 `server/tool` 白名单，在 `pool.Tools(dir)` 之后、`ToolName` 合成之前过滤）、`api/contractimpl/prompt.go`（两组各自的技能目录与 MCP 工具）。
- **测试**：`internal/skills/filter_test.go`（白名单命中、空集得空集）；`internal/mcp/scope_test.go`——`server/tool` 只出那一个、`server/*` 出整台且不泄漏别的服务器、空集一个不出、超长名字带哈希时按对匹配仍然生效；`api/contractimpl/prompt_test.go`——领导班子默认没有任何 MCP 工具，即便服务器已连接。
- **验证**：`go test ./internal/skills/... ./internal/tools/...`
- **依赖**：T1（同一处组装点）。

## T3 · 梯队配置模型与校验

- **行为**：解析 `agent.teams[]`：`name` 唯一必填；`leadership.lead.model` 必填；`staff.members[]` 可空；两组各有 `scope{skills,mcp}`。校验：重名、缺 lead、模型解析不到、skill 名不存在、`scope.mcp` 条目形状非法（必须是 `server/tool` 或 `server/*`）——错误信息指名哪个梯队哪个字段。**服务器/工具当前连不上时不拒绝保存**（MCP 连接是运行时的，配置不该因为服务器暂时没起就存不进去），但保存时返回一条 warning 供 UI 标出未解析项。
- **文件边界**：`internal/agentconfig/teams.go`（新）、`internal/agentconfig/agentconfig.go`（`Config` 增 `Teams`）。
- **测试**：`internal/agentconfig/teams_test.go`——五类校验各一条、未连接的 MCP 条目不阻断保存、合法配置一条（断言 scope 原样搬出）。
- **验证**：`go test ./internal/agentconfig/...`
- **依赖**：T2。

## T4 · 契约：梯队管理与会话切换

- **行为**：`GET /api/team`（列表，含两组成员、scope、每项净值上下文与单价）、`POST /api/team`（保存）、`DELETE /api/team/{name}`；`POST /api/session/{id}/team`（手动换班子：同一事务写回 `team`/`model`/`agent`，发布 `session.team.changed`）。`model/session.go` 增 `Team` 列并迁移。
- **文件边界**：`api/contract/ops_team.go`（新）、`api/contract/schemas.go`、`api/contractimpl/team.go`（新）、`api/contractimpl/session_ops.go`（切换）、`api/contractimpl/boot.go`、`model/session.go`、`api/contractimpl/mapping.go`、`api/contract/sse.go`（事件）。
- **测试**：`api/contractimpl/team_test.go`——空配置返回空列表；保存后读回一致；删除后会话里残留的 team 名不报错（降级单干）；`api/contractimpl/team_switch_test.go`——切换后三列同时变、事件发出、删除梯队后再切换报明确错误。
- **验证**：`go test ./api/contractimpl/...` 然后 `pnpm generate`（`git diff` 只含预期生成物）。
- **依赖**：T3。

## T5 · `subagent` 工具与一次性子会话

- **行为**：领导班子成员调用 `subagent{agent, description, prompt}`：建 `parentID` = 当前会话的子会话，用**干部成员组**的模型与工具面跑一轮，寿终销毁运行时对象（转录落 `session_entry`，可查不可见）。工具**结果内容**是五字段信封，超 400 token 由系统截断并附 `transcript: <childID>`；工具结果 **metadata 带 `sessionID`**，让现有前端渲染器直接接上。
- **权限**：worker 的权限询问一律 `save=false`（不落盘），避免耗材改掉人类的长期授权（TODO #1：`permission.saved` 无撤销入口）。
- **文件边界**：`internal/tools/subagent/spawn.go`（新，工具定义 + 信封组装 + 截断）、`internal/tools/builtin.go`（只在 `leaderTools` 里注册）、`api/contractimpl/prompt.go`（注入 runner）。
- **测试**：`internal/tools/subagent/envelope_test.go`（正常/超长截断/缺字段补默认/`status` 与指针不被截掉）；`api/contractimpl/subagent_test.go`——子会话有 `parentID`、工具结果 metadata 带 `sessionID`、一把手重放历史里**不含** worker 的工具往返、worker 的 loadout 里没有 `subagent`。
- **验证**：`go test ./internal/tools/... ./api/contractimpl/...`
- **依赖**：T0、T1、T2、T4。

## T6 · 会话里手动换班子

- **行为**：会话头的梯队标识可点，列出其它梯队，选中后调 `POST /api/session/{id}/team`；时间线插入一条分隔（`A → B · 手动切换`），旧段默认折叠。切换时若有 worker 在跑：等它结束并把信封留在上下文，或取消并留痕——不静默丢。
- **文件边界**：`ui/packages/app/src/session/header/*`、`ui/packages/app/src/session/timeline/*`（分隔行）、`runtime/i18n/en.ts` + `zh.ts`。
- **测试**：`ui/packages/app/src/session/header/team-switch.test.ts`——选项来自 `team.list`、当前梯队被排除、切换请求体形状正确。
- **验证**：`tsc --noEmit` 清零 + Playwright CDP 真浏览器点击确认分隔行出现。
- **依赖**：T4。

## T7 · 设置页

- **行为**：设置 → server 作用域新增"干部梯队"页。左：梯队列表（无排序语义，纯列表）。右：名称 + **两个组卡片**——领导班子（一把手模型 + 知悉范围）、干部成员（模型列表 + 知悉范围）。
  - 知悉范围两项：**技能**（多选）、**MCP**（**工具级**选择器：服务器 → 工具两级，每台服务器一个"整台"开关。领导班子的默认值是"一个都不选"）。
  - 工具一栏只读展示，不可编辑：领导班子"7 项 · 含 shell（紧急用）· 无直接写工具"，干部成员"15 项"。
  - 模型行右侧只跟两个派生小字（净值上下文、单价），不设独立字段。
  - 未连接的 MCP 服务器在列表里灰显并标"未连接"，保存不阻断（T3 的 warning 落在这里）。
  - 页面上不出现：接任顺序、副职、审查、预算填写。
- **文件边界**：`ui/packages/app/src/settings/teams/*`（新）、`settings/shell.tsx`、`settings/pages.ts`、`runtime/i18n/en.ts` + `zh.ts`。
- **测试**：`ui/packages/app/src/settings/teams/machine.test.ts`——保存请求体形状（两组 + scope）；引用了不存在的 MCP 服务器时该行标红且保存禁用。
- **验证**：`tsc --noEmit` 清零 + 真浏览器打开设置页确认渲染与文案。
- **依赖**：T4、T1、T2、T3。

---

## 顺序

T0 ∥ T1 → T2 → T3 → T4 → {T5, T6, T7}。T5 是主体，先做。

## Review Focus（测试盖不住、按危害排序）

1. **工具面回归**：少给一个工具无人受伤，多给一个直接的写工具整套设计就废。测试把 `leaderTools` 逐项列死，并断言 MCP 工具对领导班子**默认一个都不进**。`shell` 是已知的软肋——它留在表里是刻意的，但要确保它是**因为提示词限定用途而安全**，而不是因为没人测。分工：代码保证"没有直接写工具"，提示词保证"shell 不顺手用"，两者都不能省。
2. **MCP 名字合成的不变量**：`internal/mcp/name.go` 明文保证"没人把合成名解析回来"。白名单若用字符串前缀判断，`server_tool` 与 `serverx_tool` 就能互相骗过；超长名字还带哈希尾巴。测试必须覆盖 `demo/tool` vs `demo_x/tool` 这类旁路。
3. **提示词冻结**：一把手提示里混进任何每回合变化的东西（余额、时钟、todo），prompt cache 全废，而且症状是"变慢变贵"，不会报错。测试断言渲染结果对同一会话两次调用逐字节一致。
4. **普通会话零变化**：没配梯队时，提示词、工具面、技能与 MCP 可见性必须与今天一致。这条最容易被 T0/T1 顺手改坏，用逐字节回归守住。
5. **信封的 token 计数不准**：Go 侧无分词器，400 token 按字节保守估；`status` 与 transcript 指针永不被截掉。
6. **切换的一致性**：`team`/`model`/`agent` 三列同一事务，漏一列 = "刷新前正常、刷新后回到旧一把手"。
7. **子会话泄漏进父上下文**：`replayMessages` 只回放 `Type=="message"`；有人给子会话消息改类型，worker 往返就会渗进一把手历史。
8. **worker 权限不落盘**：漏掉 `save=false` 时，耗材能永久改写人类的授权，而且无法撤销（TODO #1）。

## 待批准

Spec 与计划等你确认后再动代码。确认后从 T0/T1 起，每个任务先写失败测试，`sdd` 记台账。

---

## 实施状态（2026-12-05）

### 验收证据（可复跑的原文）

| 检查 | 命令 | 结果 |
|---|---|---|
| 后端构建 | `go build ./...` | `BUILD_OK` |
| 后端全量 | `go test ./internal/... ./api/...` | 过滤 `ok`/`no test files` 后无输出（无 FAIL） |
| 分任务包 | `go test ./internal/agent/ ./internal/tools/ ./internal/tools/subagent/ ./internal/skills/ ./internal/mcp/ ./internal/tooling/ ./internal/agentconfig/ ./api/contractimpl/` | 八个包逐行 `ok` |
| 文风 | `go test ./internal/agent/ -run "TestRoleBlocksKeepTheWritingStyle\|TestStaffBlockStatesTheOneLineRule" -v` | 两条 `--- PASS`，`ok auth/internal/agent 0.013s` |
| 前端基线 | `git worktree add /tmp/baseline-head HEAD --detach` 后同 tsconfig 跑 `tsc --noEmit` | 基线 `177`；本树 `177`；`diff` 两侧错误**文件名集合**为空 → 零新增 |
| 真服务端冒烟 | `POST/GET/DELETE /api/team` | 保存 200 `{"warnings":[]}`；列表两组独立 scope + `net_tokens` 989031/988277；删除 204 后列表 `{"data":[]}` |
| 真浏览器 | CDP 打开 `/settings?tab=teams` | 导航「干部梯队」、标题与描述、领导班子/干部成员两卡、"工具面由代码固定"、保存按钮均渲染；`=== ERRORS === (none)` |

| 任务 | 状态 | 证据 |
|---|---|---|
| T0 角色块与组装 | 完成 | `go test ./internal/agent/` — `leader.md`/`worker.md` 经 `prompts.RoleSource` + `RenderSource` 组装；普通会话分支逐字节回归（`TestSystemPromptReturnsBaseUntouchedForAnOrdinarySession`）；文风断言 `TestRoleBlocksKeepTheWritingStyle`（禁用词）与 `TestStaffBlockStatesTheOneLineRule` |
| T1 工具面锁死 | 完成 | `TestLeaderToolFaceIsTheLockedList`（逐项含顺序）／`TestLeaderToolFaceHasNoDirectWriteTool`／`TestStaffToolFaceHasNoDelegationOrHumanChannel`／`TestLoadoutRoundTripsARestrictedFace`／`TestLoadoutTreatsAnEmptyFaceAsNothing` |
| T2 技能与 MCP 按组 | 完成 | `internal/skills/only_test.go`；`internal/mcp/pick_test.go`（按 `ToolInfo{Server,Name}` 配对、`demo` vs `demo_x` 旁路、超长名带哈希）；`internal/tooling/pick_test.go`（`server/tool`、`server/*`、拒绝多斜杠） |
| T3 梯队配置与校验 | 完成 | `internal/agentconfig/teams_test.go`（重名／缺 lead／未知模型／未知技能／非法 MCP 条目／未连接只警告） |
| T4 契约与会话绑定 | 完成 | 单测：`team_http_test.go`（空列表、交接清空 204、未知梯队 404、未知会话拒绝、保存体不带派生字段能解码）；`team_internal_test.go`（净值按工具面不同、`windowFromListing`、`resolveTeamModel`）。真服务端冒烟：`POST /api/team` → 200 `{"warnings":[]}`；`GET /api/team` → 两组各自 scope、`context_window:1000000`、净值 989031（领导）vs 988277（成员，差 754 = 两套工具面的开销差）；`DELETE` → 204 |
| T5 `subagent` 与信封 | 完成（未打真实模型） | `internal/tools/subagent/envelope_test.go`（五字段、单行化、400 token 上限、截断后保留 transcript 指针、runner 失败转 failed 信封）；`api/contractimpl/subagent_test.go`（报告解析与散文兜底）。runner 建子会话 + 成员工具面已接线，未对真实 provider 端到端跑过 |
| T6 会话里换班子 | 完成 | `session/composer/team-pill.tsx` + `team-pill-machine.ts`（选项、扁平入参、标签、信封归一）；`bun test src/session/composer/team-pill-machine.test.ts` → **6 pass**；CDP 真浏览器：pill 显示`单干` → 菜单列出 `crew-a`/`crew-b` → 点 `crew-a` → pill 变 `crew-a`，服务端 `POST /api/session/ses_1e0f…/team` → **204**，`GET /api/session` 回读 `team=crew-a`，`=== ERRORS === (none)` |
| T7 设置页 | 完成 | `settings/teams/teams.tsx` + `machine.ts` + `pages.ts`/`route.ts`/`shell.tsx` + `en.ts`/`zh.ts`；**MCP 是服务器 → 工具两级选择器**（`api.mcp.list` 取服务器、`api.mcp.server.get` 的 `tools[]` 取工具，整台开关 + 单工具复选框，写回 `server/*` 或 `server/tool`）；`bun test src/settings/teams/machine.test.ts` → **10 pass**；`tsc --noEmit` 177（零新增）；CDP 真浏览器打开 `/settings?tab=teams`，导航／标题／两组卡片／"工具面由代码固定"／保存按钮全部渲染，控制台零错误 |

### 补齐的验收（上一轮列为未完成的四项，现已闭环）

| 项 | 证据 |
|---|---|
| UI 单测 | `bun` 在 `/home/pinenut/.bun/bin/bun`（只是没进 PATH，`which bun` 会误报缺失）。`bun test src/session/composer/team-pill-machine.test.ts src/settings/teams/machine.test.ts` → **16 pass / 0 fail / 41 expect()** |
| 换班子 pill | CDP 真浏览器全链路见 T6 行：pill 文案变化 + 服务端 204 + `team=crew-a` 回读 |
| `sdd` 台账 | `sdd done` 逐任务写入 `.superpowers/sdd/2026-12-05-cadre-team/progress.md`，Task 1–8 各一行，附命令与输出 |
| MCP 两级选择器 | T7 行：服务器列表来自 `api.mcp.list`，工具列表来自 `api.mcp.server.get` 的 `tools[]`，整台/单工具双态写入 `server/*` 与 `server/tool`；`machine.test.ts` 覆盖"整台授权覆盖单工具、勾单工具替换整台、取消整台清空" |

### 仍未闭合（如实记录）

1. **模型引用要写 `providers[].name`（slug），不是显示名**：冒烟时 `大肥鱼V2/deepseek-flash` 被拒、`dafeiyu/deepseek-flash` 通过；设置页占位符只写 `provider/model`，第一次很容易填错。
2. **成员 run 未对真实 provider 端到端跑过**：`subagent` 工具与 runner 已接线，单测覆盖信封/解析/截断，但没有一次真实模型调用穿过它。

### 浏览器抓到的一个真 bug（已修）

UI 调 `POST /api/session/{id}/team` 一开始回 **422**：这个客户端用**扁平入参**（`heyapi-adapter/call.ts` 的 `split()` 把 path 键平铺取出、其余进 body），我写成了 `{ path: { sessionID }, body: { team } }`，于是 `sessionID` 没进 path、`team` 埋在 `body` 里，服务端判定缺字段。改成 `{ sessionID, team }` 后 204。教训：这类形状错误 `tsc` 一定看不出来（类型是 any 友好的），只有真请求或真浏览器能抓。

### 冒烟抓到的一个真 bug（已修）

`team.save` 最初要求入参带 `net_tokens`（`TeamMemberInfo` 没有 omitempty，huma 就把它当必填），于是设置页一保存就是 422 —— `tsc` 看不见这类错误，只有真请求能。修法是把入参拆成独立类型（`TeamSaveTeam`/`TeamSaveGroup`/`TeamSaveMember`），只表达配置的那一半，派生字段一律由服务端算；回归测试 `TestTeamSaveDecodesWithoutDerivedFields` 钉住"不带派生字段必须走到校验而不是被 schema 挡掉"。
