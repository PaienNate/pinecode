# prewalk / hashline 完整移植——交接文档

> 编写时间：2026-12-09
> 目标：把 `/tmp/oh-my-pi` 的 **prewalk** 与 **hashline** 两个功能**完整**移植到 PineCode，最终 squash 成**恰好两个提交**（`feat(prewalk): …`、`feat(edit): 移植 hashline…`）。

## TL;DR 当前状态

- **代码可编译、全仓测试全绿**：`go build ./...` 通过，`go test ./...` 退出码 0。
- **但功能移植未完成。** hashline 已从"完全不可用"修到"核心可用 + 安全边界补齐"；prewalk 只补了交接正确性与 plan-yolo 事务，**auto / 命令 / 启动标志 / 恢复这一整套生命周期基本没做**。
- **工作区有 22 个已修改文件 + 3 个新文件全部未提交。** HEAD 仍是那两个原始功能提交 `d4b95f9`(prewalk) 与 `eafbd60`(hashline)，**尚未 squash**。
- 参考实现：`/tmp/oh-my-pi`，commit `9866fb8`（2026-12-07）。上游 hashline 在 `crates/edit/src/modes/hashline/`（15 个文件），prewalk 在 `packages/coding-agent/src/session/prewalk.ts` + `docs/prewalk.md`。

## 验证基线（接手后第一步照跑）

```bash
# 必须用 zsh：bash 下 node 是 v18，pnpm/vite 会炸
cd /home/pinenut/GolandProjects/pinecode
zsh -lic 'go build ./...'          # 期望：无输出
zsh -lic 'go test ./...'           # 期望：EXIT=0，无 FAIL
zsh -lic 'git diff --check'        # 期望：无输出
```

最近一次实测：`go build ./...` 无输出；`go test ./...` 全绿；定向
`go test ./internal/hashline ./internal/tools/fs ./internal/prewalk ./api/contractimpl` 全绿。

## 已完成（每项都有测试证明，不要回退）

### hashline

| 修复内容 | 位置 | 测试 |
|---|---|---|
| `input` 真正进入 `edit` 工具（schema `anyOf` + 分派到 `executeHashline`） | `internal/tools/fs/edit.go` | `TestEditToolExecutesHashlineInput` |
| payload 行尾空格/Tab 保真（不再被 `TrimRight` 吃掉） | `internal/hashline/parse.go` `Parse` | `TestParsePreservesTrailingWhitespaceInBody` |
| 拒绝批次不污染 clipboard register（整批 clone→commit） | `internal/hashline/apply.go` `Apply`/`clone` | `TestApplyFailureDoesNotCommitClipboard` |
| 逐文件提交：第二个文件写失败时只记录成功前缀 | `apply.go` `ApplyWithCommit` | `TestApplyWithCommitRecordsOnlySuccessfulWrites` |
| 同路径 section 合并 + 冲突 tag 拒绝 | `parse.go` `mergeSections` | `TestParseMergesSectionsForTheSamePath`、`TestParseRejectsConflictingTagsForSamePath` |
| 宽松范围写法（`2-3`/`2=3`/`2..3`/`2…3`/`2 3`/`2`/`2.=`）、小写 tag 归一化、行号校验、10 万行上限 | `parse.go` `parseLocator`/`parseLine`/`isTag` | `TestParseUpstreamRangeSpellings` |
| 剪贴板 vs 正文区分（无冒号=剪贴板粘贴）、`CUT` 不能带 gap、块后插入落点 | `parse.go` `parseOp`、`apply.go` `resolve` | `TestParseClipboardAndBodyAreDistinct`、`TestApplyInsertsAfterEntireBlock` |
| 文件级操作约束（每段一个 `REM`/`MV`，`REM` 只配 `CUT`） | `parse.go` | `TestParseRefusesConflictingFileOperations` |
| **tag 算法改为上游 XXH32**（逐行剥尾随空格/Tab/CR） | `store.go` `Tag`/`xxhash32` | `TestTagMatchesUpstreamXxhashVector`（向量 `""`→`5D05`、`"hello\n"`→`5BF9`、`"a \n b\t\r\nc"`→`80BA`） |
| 路径 canonical 化：read/grep/edit 用同一物理 key，输出仍用模型输入路径 | `fs/read.go`、`fs/anchors.go`、`fs/hashline_edit.go` `canonicalPath` | `TestHashlineSnapshotUsesCanonicalPathAcrossAliases` |
| 不同路径别名指向同一文件 → 拒绝并提示合并（上游语义） | `fs/hashline_edit.go` | `TestHashlineRejectsSectionsThatResolveToSameFile` |
| plan mode 下 `REM`/`MV` 拒绝；`MV` 已存在目标拒绝；源/目标冲突检测 | `fs/hashline_edit.go` | `TestEditToolHashlineRespectsPlanModeForFileOperations`、`TestEditToolHashlineMoveRefusesExistingDestination` |
| stale-tag 恢复（统一偏移的安全子集）+ stale `REM`/`MV` 始终拒绝 + seen 区间不放大 | `apply.go` `remapSection` | `TestApplyRecoversStaleTagAfterUniformLineShift`、`TestApplyDoesNotRecoverWhenAnchoredLineChanged`、`TestApplyDoesNotRecoverStaleFileOperations`、`TestStaleRecoveryDoesNotBroadenSeenRanges` |
| 裸快照行 `N:TEXT` / `N\|TEXT` 恢复为单行 `PUT`，重复行号拒绝 | `parse.go` `parseSnapshotRow` | `TestParseRecoversSnapshotRows`、`TestParseRecoversNumberedSnapshotRows`、`TestParseRejectsDuplicateSnapshotRow` |
| `-old` 旧行断言：有 `+new` 时忽略，无正文时报错 | `parse.go`（`assertions`） | `TestParseAcceptsDiffOldRowsAsAssertions`、`TestParseDropsOldDiffRowsWhenReplacementExists` |
| session 删除释放 hashline store | `api/contractimpl/session.go` `hashline.Forget` | 无独立测试 |
| `local://` 悬空/存在符号链接都不能逃出会话根 | `fs/local.go` `ResolveLocal`/`resolveLocalSymlinks` | `TestResolveLocalRejectsSymlinkEscape`、`TestResolveLocalRejectsDanglingSymlinkEscape`、`TestResolveLocalAllowsMissingDirectories` |

### prewalk / plan-yolo

| 修复内容 | 位置 | 测试 |
|---|---|---|
| handoff 持久化失败**不**消费 arm、可下回合重试（`Fire` 只读、`Complete` 才消费） | `internal/prewalk/prewalk.go`、`api/contractimpl/runs.go` `finishPrewalk` | `TestFinishPrewalkCanRetryAfterPersistenceFailure` |
| 手动切模 disarm 活动 handoff；切模失败不 disarm | `runs.go` `selectModel` | `TestManualSelectionDisarmsLivePrewalk`、`TestManualSelectionFailureKeepsPrewalkArmed` |
| run 注册前发生切模 → 捕获的 epoch 失效，旧 coordinator 不启用 | `runs.go` `begin`/`modelEpoch` | `TestSelectionBeforeRunRegistrationInvalidatesCapturedEpoch` |
| 交接持久化（marker + session model）同一事务 | `api/contractimpl/prewalk.go` `recordPrewalkHandoff` | `TestPlanYoloApprovalAndModelCommitTogether`（回滚分支） |
| plan-yolo：`propose` 成功才触发交接（普通 write 不触发） | `prewalk.go` `NewWithTrigger` | `TestConfiguredTriggerRequiresSuccessfulProposal` |
| 计划批准绑定内容摘要（批准后文件被改 → 拒绝提交） | `api/contractimpl/planmode.go` `planProposal` | `TestPlanProposalBindsReviewedContent` |
| plan mode 工具白名单 + 非 plan 模式 `propose` 报错 | `planmode.go` `planToolAllowed`、`internal/tools/plan/propose.go` | 见"待办 D" |

## 未提交改动清单（22 改 + 3 新）

```
M api/contractimpl/planmode.go        M internal/hashline/apply.go
M api/contractimpl/prewalk.go         M internal/hashline/hashline_test.go
M api/contractimpl/prewalk_wiring_test.go  M internal/hashline/parse.go
M api/contractimpl/prompt.go          M internal/hashline/store.go
M api/contractimpl/runs.go            M internal/prewalk/prewalk.go
M api/contractimpl/session.go         M internal/prewalk/prewalk_test.go
M api/contractimpl/session_active_test.go  M internal/tooling/env.go
M api/contractimpl/session_switch.go  M internal/tools/fs/anchors.go
M internal/tools/fs/edit.go           M internal/tools/fs/hashline_edit.go
M internal/tools/fs/local.go          M internal/tools/fs/local_test.go
M internal/tools/fs/read.go           M internal/tools/plan/propose.go

新增：api/contractimpl/planmode_test.go
      internal/tools/fs/edit_test.go
      docs/superpowers/plans/2026-12-09-port-handoff.md（本文档）
```

**归属**：hashline 相关 → hashline 提交；`planmode.go`、`prewalk.go`、`runs.go`、`session_switch.go`、`session_active_test.go`、`tooling/env.go`、`tools/plan/propose.go`、`prompt.go` → prewalk 提交（plan-yolo 属于 prewalk 批次）。

## 剩余任务

### A. hashline parser 仍缺的上游容错（优先级：高）

上游 `parser.rs` + `tokenizer.rs` 支持但本地**没有**的输入形态：

1. **`*** Update File:` / `*** Add File:` / `@@ -1,2 +4,3 @@` 污染提示**
   本地只报 "unexpected envelope row"，上游 `contamination_message()`（`parser.rs:805`）会给出可执行的纠正提示。
   位置：`internal/hashline/parse.go` 的 `strings.HasPrefix(trimmed, "***")` 分支。
2. **裸 body 行自动加 `+`**（`BARE_BODY_AUTO_PIPED_WARNING`）
   上游把 `PUT 2.=3:` 后面不带前缀的行当正文并警告；本地要求必须 `+`。
3. **Markdown 项目符号**（`MINUS_BULLET_AUTO_PIPED_WARNING`）
   `- item` 全是项目符号形状时当字面内容而非断言行。
4. **空 `PUT N.=M:` = 删除**（`EMPTY_PUT_AUTO_CUT_WARNING`，`parser.rs:474`）
   本地目前只拒绝空插入，未把空替换当删除。
5. **`is_header_shaped` 畸形头检测**（`malformed_header_row_message`）
   防止把写错的 op 当正文写进文件。
6. **完整 warnings 通道**
   本地 `internal/hashline/*.go` 里 **`grep warnings` 零命中**——上游 `Parsed.warnings` 会回显给模型，本地全部丢弃。
   需要：`Patch` 增加 `Warnings []string`，工具层拼进返回文本。
7. **`MAX_EXPANDED_RANGE_LINES = 100_000` 的展开校验位置**
   本地只在 `parseLine` 上限，上游在 `validate_range` 里按区间长度校验。

**验收**：每条加一个 `internal/hashline/hashline_test.go` 用例，期望"接受/拒绝"与上游 `crates/edit/tests/hashline_parse.rs` 同名用例一致。

### B. hashline stale-tag recovery 仍是保守子集（优先级：中高）

本地 `apply.go remapSection` 只做"所有行唯一匹配 + 统一偏移"。上游 `recovery.rs` 还有：

1. `context_preserved()`——用语法节点链比对锚点是否还在**同一构造**里（防重复代码误映射）。
2. `aimed_at_authored_lines()`——识别"模型用了未打 tag 的当前行号"，拒绝偏移重放。
3. `relocate_lines()`——mismatch 回复里给出锚点新位置。
4. **mismatch 回复**：打印当前 tag + 锚点上下 N 行，并把打印过的行记为 seen（`record_reply_provenance`），使重试无需再读。
5. **tag 来自另一个文件**检测（`tag_from_other_file_error`）。
6. **no-op 循环升级**：同一 payload 第 3 次空操作转硬错误（`no_change_loop_diagnostic`，上游测试 `identical_noop_escalates_on_third_attempt`）。
7. **seen-line reveal**：未读行时把行号与原文回显（`SEEN_LINE_REVEAL_CAP = 40`），超长行要求 `:raw`。

**验收**：对应 `crates/edit/tests/hashline_patcher.rs` 的用例逐条搬。

### C. prewalk 生命周期（优先级：最高，缺口最大）

上游 `prewalk.ts`（896 行）本地只有 ~230 行状态机。**完全没移植**的部分：

1. **auto 任务作用域**（`beginAutoTask`，`prewalk.ts:318`）
   自动 handoff 属于"arming 它的那个任务"；下一个任务要**回到源模型**再判定。本地 auto 判定只做一次、没有回收。
2. **`/prewalk`、`/prewalk restart [from] [into]`、`/prewalk off` 斜杠命令**
   动作型命令（非提示词模板），本地 `api/contractimpl/commands.go` 只认模板。
3. **启动标志** `--prewalk` / `--no-prewalk` / `--prewalk-into`
   `--no-prewalk` 还要 `suppressAutoPrewalk` 到 `/new`。
4. **`/new` 恢复规划模型**（`resetForNewSession`，`prewalk.ts:247`）
5. **`escalate` 模式 + `prewalk.from`**（`#escalate`，`prewalk.ts:365`）
6. **noop 检测**（`#isNoop` / `prewalkWouldBeNoop`）：目标 == 当前模型与思考等级时直接 disarm，不切换。
7. **`session.prewalk.armed` / `.disarmed` 事件**（本地只发 `session.prewalk.decision`）。
8. **裁判用量统计**：`Source: "prewalk-judge"`，本地未记。
9. **子代理 prewalk**（`packages/coding-agent/src/task/prewalk.ts`）——设计文档明确说"不做"，需与需求方确认。
10. **思考等级变化也算手动选择**（`releaseHandoff` 在 `agent-session.ts:14361` 也挂钩 effort）。

**验收**：`packages/coding-agent/test/agent-session-prewalk*.test.ts`、`prewalk-startup-degradation.test.ts` 的语义逐条翻成 Go 测试。

### D. plan-yolo 细节（优先级：中）

1. **工具面保存/恢复**
   本地 `api/contractimpl/planmode.go` `planToolAllowed` 是**硬编码白名单**（`case "read", "grep", ...`）。上游保存原工具面、批准后原样恢复（`restoreNonMCPToolPresentation`）。
2. **计划自动保存**（`plan-mode/plan-autosave.ts`）：批准后把计划落到工作区一份。
3. **plan-yolo 交接提示词**（`prompts/system/plan-yolo-handoff.md`）：本地只切模型，没给接手模型"计划在哪、要做什么"的提示。
4. **`propose` 现在非 plan 模式会报错**
   `internal/tools/builtin.go:54` 让 `propose` **始终**在 loadout 里，`internal/tools/plan/propose.go` 在 `env.ProposePlan == nil` 时返回 `errors.New("propose: plan mode is not active")`。
   **需要决策**：是把它从非 plan 模式的 loadout 里移除（更接近上游），还是保留报错。目前没有测试覆盖这条路径。

### E. 收尾（优先级：必须）

1. **文档**：`docs/` 下没有 prewalk 用户文档；`docs/superpowers/specs/2026-12-07-prewalk-design.md` 是设计稿且部分描述与实现不符（例如它写"再做 local://"，实际已做）。
2. **前端**：`ui/packages/app/src/settings/prewalk/prewalk.tsx` 存在且已接入；`ui/openapi.huma.json` 已生成。若改契约需重跑：
   ```bash
   zsh -lic 'cd ui && pnpm generate'
   ```
3. **squash 成两个提交**（**尚未做**）。
   当前 HEAD：`d4b95f9`(prewalk) → `eafbd60`(hashline)，工作区一堆未提交改动。
   建议顺序：
   - 先把 hashline 相关改动 `git add` 后 `git commit --fixup=eafbd60`（或直接 `git commit --amend` 前先 stash prewalk 部分）。
   - prewalk 相关改动 `git commit --fixup=d4b95f9`。
   - `git rebase -i --autosquash HEAD~2`，最终**恰好两个提交**。
   - squash 后重跑 `go build ./... && go test ./...`。
4. **提交前**：`gofmt -w` 所有改动的 Go 文件；`git diff --check` 必须干净。

## 已知行为变更（需评审确认）

| 变更 | 影响 | 位置 |
|---|---|---|
| hashline tag 从 CRC32 改为 XXH32 | **旧会话已记录的 tag 全部失效**，需重新 read 一次 | `internal/hashline/store.go` `Tag` |
| `tag` 忽略行尾空格/Tab/CR | CRLF↔LF 互换不再算变更（与上游一致） | 同上 |
| `propose` 在非 plan 模式报错 | 普通会话调用 `propose` 从"假装成功"变成硬错误 | `internal/tools/plan/propose.go` |
| 手动切模会 disarm 进行中的 handoff | 与上游"人工选择优先"一致 | `api/contractimpl/runs.go` `selectModel` |

## 上手顺序建议

1. 跑"验证基线"三条命令，确认全绿。
2. 读 `internal/hashline/parse.go`、`apply.go`、`store.go` 三个文件（共约 1200 行）——这是 hashline 全部实现。
3. 按 **C（prewalk 生命周期，缺口最大）→ A（parser 容错）→ B（recovery）→ D（plan-yolo）→ E（收尾）** 推进。
4. 每个任务：先写失败测试 → 实现 → 定向测试绿 → 再动下一个。
5. 全部完成后再做 E.3 的 squash。

