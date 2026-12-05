# 会话目标：实施与验收计划

规格：`docs/superpowers/specs/2026-12-05-session-goal-design.md`。基线 `53d10cb`；用同名 worktree 的临时 DB、受控模型服务和浏览器验收，不改主工作区数据。每项先用测试表达行为并检查 RED 原因，再写实现。Go/pnpm 命令均在 `zsh -lic` 环境中运行。

## Task 1: 命令语法

在 `internal/goal/command.go` 实现纯解析，不接 worker。表驱动 `TestParseGoalCommand` 覆盖状态/别名、确认替换、Unicode 上限、预算后缀与溢出、仅前导选项是 flag。验证：`go test ./internal/goal -run TestParseGoalCommand`。无依赖。

## Task 2: 日志状态与版本

`internal/goal` 用 SQLite session entry 重建最新 snapshot 与同 id 的后续 event，保存 boot 和单调版本；clear 用 null，更新用事务，不扫描整段对话。`TestGoalStore` 覆盖长日志、旧判定被拒、重启暂停、清除、fork/revert 不复活。验证：`go test ./internal/goal -run TestGoalStore`。依赖 1。

## Task 3: 端点、事件和命令接线

`api/contract/ops_session.go` 声明 get/update/remove，`api/contractimpl` 统一处理 prompt、command 和 REST 操作；Stop 在没有运行中的 agent 但有 active goal 时也要能阻止下一轮。事务提交后发布 set/changed/ended。
`TestGoalHTTP` 断言状态码、完整 body、SSE、菜单入口、错误不落库。验证：`go test ./api/contractimpl -run 'TestGoalHTTP|TestAdmissionDoesNotWait'`；`cd ui && pnpm generate`。依赖 1–2。

## Task 4: 现有状态条订阅契约

`gui-plugins/src/goal` 的快照读生成客户端，changed 读共享事件；删旧 TS goal schema 和引用；不改变按钮的 command 路径。保留 machine.test.ts 的迟到快照、切换会话和并发按钮断言；用生成状态替换 fixture decoder。逐个改动包运行 `pnpm exec tsc --noEmit`；`cd ui && pnpm build`。浏览器开两页验证设置、暂停、恢复、清除与后端重启。依赖 3。

## Task 5: 可验证的独立判定

`internal/goal` 实现有界 digest、judge prompt、判定解析；`api/contractimpl` 适配独立 provider，不借用 worker 的流或工具。`TestGoalDigest`、`TestGoalVerdict` 覆盖归属、裁剪、工具失败、声明不算证据、坏 JSON、矛盾清单和超时。验证：`go test ./internal/goal -run 'TestGoalDigest|TestGoalVerdict'`。依赖 2。

## Task 6: 复用 worker 的续跑

在 `admission.go`、`prompt.go` 的 worker 槽内区分用户输入与合成输入；idle 持久化后才判定，记录本轮归属；合成消息持久化 marker、UI 显示区别于用户。`compaction.go` 确保超过 2000 条时仍取最近折叠及尾部。`TestGoalSupervisedTurns` 驱动受控模型至少三轮至完成，断言消息、idle、inbox、判定顺序及恢复；`TestGoalLongReplay` 检查折叠。验证：`go test ./api/contractimpl -run 'TestGoalSupervisedTurns|TestGoalLongReplay|TestAdmission'`。依赖 3、5。

## Task 7: 让位与停止护栏

监督器对等待/判定结果做版本检查；识别 pending、用户 Stop、工具成功、重复阻塞与错误类型。设置 rounds/stalls、token 用尽仅一次 wrapup；补 `internal/config` 默认值与 schema。`TestGoalGuards` 测预算/轮数/错误分类；`TestGoalRaces` 用阻塞 judge 重现陈旧结果与用户输入并发。验证：`go test -race ./internal/goal ./api/contractimpl -run 'TestGoalGuards|TestGoalRaces'`。依赖 6。

## Task 8: 可选复核与使用引导

默认不复核并如实标记；打开配置后仅 met 进入只读 verifier，不允许写工具；拒绝或不可用不得记为已复核完成。复用已有受限 face；增加 bundled goal-writer 技能和中英文配置/使用说明。`TestGoalVerify` 检查默认关闭、拒绝和接受，`TestGoalWriter` 检查真实技能目录。验证：`go test ./api/contractimpl ./internal/skills -run 'TestGoalVerify|TestGoalWriter'`。依赖 5–7。

## Task 9: 完整回归与运行证据

`go test ./...`、`go build ./...`、gofmt 差异检查、前端类型检查和 `cd ui && pnpm build`。真实 HTTP 验证 info、三个 goal op 的状态与正文，捕获 SSE 并用 Chromium 逐帧采样增长；通过真实 UI 观察三轮、完成和重启暂停，保留命令/结果。依赖全部任务。不以单元测试代替运行验收。

## Review Focus

1. 用户 Stop/clear/revert 后，慢 judge 或 verifier 写回旧状态、重启后台继续花费。
2. queue/steer 与合成回合竞争产生两次执行、空执行、丢用户输入；事务失败还发布成功事件。
3. 错会话证据、模型自述或不完整清单让判定误通过；只读复核通过 shell 间接取得写权限。
4. 长会话裁剪忽略最近折叠；预算 wrapup 再次触发 wrapup；相同毫秒并发绕过版本检查。
5. status/clear 生成响应的空值与事件不一致；切换会话时迟到快照覆盖另一个标签页状态。

## 实测记录（功能提交 `36fa294`）

- 使用隔离的临时 SQLite 后端 `127.0.0.1:14807`、本机 fixture provider 和 Chromium。P1 页面操作和 GET 回读依次为 active → paused → active → null；另一个活动目标在后端重启后页面显示「目标已暂停」，GET reason 为 `Process restarted`。
- 最终生产 UI 中：3 次工作回合均读取临时 `proof.txt`；独立 judge 三次分别返回 not_met、not_met、met，启用的无工具 verifier 再次返回 met。GET 为 complete，原因为 `Independently verified: checked fixture`。SSE 捕获 3 次 synthetic、3 次 execution.succeeded、12 个 text.delta、1 次 goal.ended。每 100ms 读取 DOM，观察到 `Proof` → `Proof checked` → `Proof checked in round 2` 等增长；最终状态条为「目标已达成」。未调用付费模型。
- `TestGoalRaces` 在 judge 收到请求后按 Stop，再放行 not_met；最终仍 paused、未新增工作回合。`-race` 护栏和 Stop 测试通过。`go build ./...`、`go test ./...` 通过。
- `pnpm generate`、UI 生产构建、client/gui-plugins 类型检查通过。构建须有主工作区被 Git 忽略的 `ui/packages/ui/src/assets` 本地资源。`pnpm dlx bun test src/goal/machine.test.ts`：10 pass、0 fail。app 的 142 个 tsc 错误和基线错误位置/错误码完全一致；schema 的 `script/pack.ts` 找不到 `@opencode/script/pack` 同样在基线复现。这两包的全量类型检查并非绿色。
