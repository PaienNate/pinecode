# 方案：修掉试新模型暴露的三个 BUG

日期：2026-12-05
状态：已实施，待验证记录
基线：`zsh -lic '…go build ./...'` 通过；`ui/packages/client` 的 `solid-data.test.ts`
有 **8 个预先存在的失败**（历史分页与子代理成本，与本方案无关，已在回退对照中确认）。

## BUG 记录（症状、复现、假设排序）

### 症状

1. 每切一次模型弹一个 `sessionMessageGet failed with … 404`。
2. 发送消息后「一点反应都没有」：失败回合没有气泡内容，应用内也没有任何提示。
3. 三个「免费」模型里 `hy4-flash-free` 不可用。

### 复现

1. 打开一个已加载转写的会话，`POST /api/session/{id}/model` 切任意模型。
   后端日志立刻出现 `GET /api/session/{id}/message/msg_<13 位毫秒>_<n>` → 404。
2. 新会话选 `hy4-flash-free` 发一条消息。上游 503，落库的助手消息是
   `{content:[{type:"text",text:""}], finish:"error"}`，idle 标记只有
   `{outcome:"failed"}`，没有任何错误文本。
3. 同上，属供应商侧，非本项目代码缺陷。

### 根因（按证据排序，已逐条证伪其余假设）

- **404**：`api/contract/hub.go:34` 用 `evt_<ms>_<n>` 造事件 id；客户端的
  `session.model.selected` 分支用 `SessionMessage.ID.fromEvent(event.id)` 把它变成
  `msg_<ms>_<n>` 当消息 id，随即 `session.message.get` 查这条消息。服务端从不写
  `model-switched` 条目，所以该请求必然 404。
- **弹成 toast**：服务端 404 走 `huma.Error404NotFound`，body 是
  `{title,status,detail}`，没有 `_tag`；客户端 `isMessageNotFoundError` 只认 `_tag`，
  于是落进 `refreshFailed` → `config.onError` → 弹窗。
- **失败无提示**：`session.execution.failed` 的契约字段是
  `Session.StructuredError`（对象），服务端却发裸字符串
  （`api/contractimpl/prompt.go`）；客户端 `errorInfo()` 读 `error.message`，
  字符串上没有 `message`，取到 `undefined`，时间线的 `Error` 行文本因此为空。
  同一条失败也没有写进 idle 标记，刷新后连线索都没有。

## 任务

### 任务 1 — 切模型不再请求一个不存在的消息

- 层：`ui/packages/client/src/solid/data.ts`（`session.model.selected`）。
- 改法：删掉 `refresh(() => session.message.get(...))`。该行是纯本地展示行。
- 回归测试：`test/solid-data.test.ts` 的
  「keeps a live model notice local instead of fetching a message nobody stores」。
  旧代码上失败（多出一次 `message.get`），新代码上通过。
- 验证：`~/.bun/bin/bun test --timeout 5000 test/solid-data.test.ts`

### 任务 2 — 失败的回合在应用内说得出话

- 层：`api/contractimpl/prompt.go`（另加 `boot.go` 的 `_tag` 错误类型）。
- 改法：
  - `failureEvent()` 构造 `Session.StructuredError` 而不是裸字符串；
  - `idleMarkerData()` 在失败时把同一个结构化错误写进 idle 标记，刷新后仍能显示；
  - 三处 `session.execution.failed` 与 idle 落库统一走这两个函数。
- 回归测试：
  - `api/contractimpl/prompt_failure_test.go`：
    「TestFailureEventCarriesTheStructuredError」「TestIdleMarkerDataCarriesTheFailureForTheTranscript」
    「TestIdleMarkerDataLeavesASuccessfulTurnWithoutAnError」。
- 验证：`go test ./api/contractimpl/ -run 'TestFailureEvent|TestIdleMarkerData'`

### 任务 3 — 404 带上 UI 读的 `_tag`

- 层：`api/contractimpl/boot.go` + 各 `session not found` / `message not found` 出口。
- 改法：新增 `taggedError`（实现 `huma.StatusError`，Huma 会把它本身当作响应体），
  以及 `sessionNotFound()` / `messageNotFound()`；替换 6 处 `humaNotFound`。
  形状对齐 `api/contract/schemas.go` 的 `SessionNotFoundErrorEncoded` /
  `MessageNotFoundErrorEncoded`，也正是 `ui/packages/client/src/promise/errors.ts`
  注释里写明「服务端会写 `_tag`」的那种 body。
- 回归测试：`api/contractimpl/contract_errors_test.go`
  「TestNotFoundAnswersCarryTheTagTheUIReads」（含消息与会话两个子用例）。
- 验证：`go test ./api/contractimpl/ -run TestNotFoundAnswersCarryTheTagTheUIReads`

### 任务 4 — 评审后补齐同类 404 与测试强化

独立评审给了 3 个 Important，逐条处理：

- **同一条 404 还有第二个出口**（`message.go` 里「行存在但投影不出这个 id」那条分支）仍返回通用
  problem 文档 → 改为 `messageNotFound`。
- **另外三族 404 同样没有标签**，而客户端确实在用这些谓词：
  - `permission.go` 两处 → `PermissionNotFoundError`（载荷 `requestID`，对齐
    `PermissionNotFoundErrorEncoded`）；
  - `form.go` 两处 → `FormNotFoundError`（载荷 `id`）；
  - `project.go` 两处 → `LocationNotFoundError`（载荷 `location.directory`）。这一族是**行为性**的：
    `ui/packages/app/src/providers/catalog/retry.ts` 靠 `isLocationNotFoundError` 决定**不重试**，
    没有标签就会一直重试一个永远不存在的目录。
- **失败事件的测试太弱**：原来断言 Go 类型，改成断言 `json.Marshal` 之后的线上形状
  （`error` 是对象且有 `type` / `message`），并给 idle 标记补了 JSON 往返测试
  （`idleMarkerData` → marshal → unmarshal → `projectIdle`）。
- `taggedError` 的响应体现在直接取契约的 `*Encoded` 结构，字段改名会**编译失败**而不是悄悄改线上形状；
  另加 `TestNotFoundConstructorsWriteTheContractTags` 钉住 5 个构造器的 `_tag` 与载荷字段。
- 删掉 idle 判定里那个永远走不到的 `case runErr != nil`（`runErr` 非空时上面已经提前返回）。

有意**不**改的，只有这一处，并说明理由：

- 其余资源（MCP、command、project、provider、skill、team）的 404 仍是通用 problem 文档：
  客户端 `errors.ts` 里没有对应谓词，没有任何消费者靠 `_tag` 区分它们。

原先列为「不改」的两处，最终都修了：

- `no location available`（`boot.go` / `project.go`）→ 改为 `locationNotFound("", …)`。
  请求根本没给目录时拿不出 `location.directory`，但空目录仍让客户端的
  `isLocationNotFoundError` 命中，停止对一个不存在的 location 无限重试。
- `FormAlreadySettledError` → `form.Service` 记住发过的 id（有界 256 条），
  `take` 区分 `ErrSettled` 与 `ErrNotFound`，`form.go` 映射成
  `FormAlreadySettledError` / `FormNotFoundError`。顺带发现客户端的 `data.ts` 读
  `error.formID` 而契约字段是 `id`，已一并改齐，否则已结束的表单仍会抛错。

### 任务 5 — 表单「已结束」与「不存在」分开

- 层：`internal/form/service.go` + `api/contractimpl/form.go` + `boot.go`。
- 改法：服务记住发过的 id（有界 256），`take` 区分 `ErrSettled` / `ErrNotFound`；
  `formAnswerFailure` 映射成 `FormAlreadySettledError` / `FormNotFoundError`；
  客户端 `errors.ts` 的载荷字段与 `data.ts` 的读取对齐契约的 `id`。
- 回归测试：`internal/form/service_test.go` 的
  「TestReplyToASettledFormDiffersFromAnUnknownOne」「TestCancelThenReplyReportsSettled」，
  以及 `tagged_error_test.go` 的 `form-settled` 子用例。
- 验证：`go test ./internal/form/ ./api/contractimpl/ -run 'TestReplyToASettled|TestCancelThenReply|TestNotFoundConstructors'`

## 不做（并说明原因）

- `hy4-flash-free`：上游 503 `model_not_found`，供应商侧没有可用渠道。本项目无可修之处，
  只能换模型或在配置里停用它。
- 其余资源（MCP、form、permission、shell、file…）的 404 仍是通用 problem 文档：
  客户端有对应谓词，但那是同一模式的另外几处，属于另一件事，未纳入本次范围。
