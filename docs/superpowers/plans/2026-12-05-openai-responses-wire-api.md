# 实施计划：OpenAI Responses 协议支持（openai 行 + wire_api + http_headers）

Spec：`docs/superpowers/specs/2026-12-05-openai-responses-wire-api-design.md`
日期：2026-12-05
状态：已批准（2026-12-05）
执行顺序：用户决定先做后端 Task 1→5，用真实中转站验证协议通后再做 Task 6→8（生成客户端 / UI / 文档）。

基线（改动前，用于区分既有失败）：
`go build ./...` 通过；`go test ./api/contractimpl/` 有一条既有失败
`TestSessionMessageListProjectsTheLog`（boot_test.go:488，工具结果未合并），与 provider 无关，
非本次引入。`./model/` 通过，`./service/provider/` 无测试文件。全量回归时该条仍红，按既有失败记录。

## 总览

给 `type: openai` 的 provider 行加两个字段：

- `wireAPI`：`""`/`chat` = 现状 `/chat/completions`；`responses` = 新路径 `/responses`
- `httpHeaders`：自定义请求头（JSON 对象），用于中转站的额外鉴权头

全链路打通：DB 行 → service → contract → UI 表单 → `llm.ProviderInput` → 新 provider 实现。

`codex` 类型不动。

## 关键约定（各任务共享，名字必须一致）

| 概念 | Go 名 | JSON / DB |
|---|---|---|
| 协议开关 | `WireAPI string` | `wireAPI` / 列 `wire_api` |
| 自定义头 | `HTTPHeaders map[string]string` | `httpHeaders` / 列 `http_headers`（JSON 文本） |
| 关键常量 | `wireAPIResponses = "responses"`、`wireAPIChat = "chat"` | — |

- 空字符串等价于 `chat`，旧行无需迁移。
- `wireAPI` 非空且类型不是 `openai` → 校验拒绝。
- 请求头应用顺序：先默认（`Authorization`、`User-Agent`），**再**用户头，即用户可覆盖默认值。
- reasoning 载体 JSON：`{"wire":"openai_responses","model":"<id>","items":[...]}`，model 不匹配则丢弃。

## 任务表

### Task 1 — llm：Responses provider 实现（核心）

- **行为**：`type: openai` + `wireAPI: responses` 的行，`Stream`/`Complete` 走 `POST {base}/responses`，
  复用 `buildResponsesParams` + `consumeResponsesStream`，输出 `StreamChunk` / `Response` 与 chat 路径同构。
- **文件**：新增 `internal/llm/responses_openai.go`；改 `internal/llm/provider.go`
  （`ProviderInput` 加 `WireAPI`/`HTTPHeaders`，`openai` 分支按 `WireAPI` 分派）。
- **要点**：base 默认 `https://api.openai.com/v1`；`api_key` → Bearer；
  effort `off` → 不发 reasoning 块，其余原样透传；
  `MaxTokens` → `MaxOutputTokens`；`tempSet`/`topP` 沿用现有语义；
  reasoning 载体 decode 校验 model。
- **测试**：新增 `internal/llm/responses_openai_test.go`（该包第一个测试文件），
  `httptest` 假 Responses 服务端断言：请求路径 `/responses`、body 含
  `model`/`input`/`store:false`/`tools`；SSE 的文本增量、`function_call`、
  `response.completed` 正确转成 `ToolCalls` 与 `StopReason`；用量四个计数映射正确。
- **回归**：同一测试文件里加一例，`WireAPI` 为空时仍打 `/chat/completions`。
- **验证**：`go test ./internal/llm/ -run 'Responses|Chat' -v`
- **依赖**：无。

### Task 2 — llm：自定义请求头注入

- **行为**：`ProviderInput.HTTPHeaders` 里的每个头出现在 Responses 请求上；用户头可覆盖默认头。
- **文件**：`internal/llm/responses_openai.go`（`option.WithHeader` 逐个应用，用户头最后）。
- **测试**：`responses_openai_test.go` 增一例，假服务端断言收到
  `X-Openai-Actor-Authorization: local-image-extension`，且未配置时该头不存在。
- **验证**：`go test ./internal/llm/ -run 'Header' -v`
- **依赖** Task 1。

### Task 3 — DB 行 + service 层字段

- **行为**：provider 行能存 `wire_api` 与 `http_headers`，读回不变。
- **文件**：`model/provider.go`（两个 GORM 列）；`service/provider/provider.go`
  （`Input` 加两字段；`Create` 写入；`Update` 空值不覆盖，与现有 `api_key` 等同语义）。
- **测试**：新增 `service/provider/provider_test.go`（该包第一个测试），用
  `model.DB` + `AutoMigrate` 起一个 sqlite，Create 后 Get 断言两字段；
  Update 传入空 `wire_api` 时保留原值。
- **验证**：`go test ./service/provider/ ./model/ -v`
- **依赖**：无（可与 Task 1 并行，但按顺序做）。

### Task 4 — 契约：wireAPI / httpHeaders

- **行为**：`provider.create` / `provider.update` 接受两字段，`provider.list` 回显。
- **文件**：`api/contract/ops_provider.go`（create/update body）；
  `api/contract/schemas.go`（`ProviderInfo` 加两字段，`omitempty`）。
- **测试**：`api/contractimpl/boot_test.go` 增 `TestProviderWireAPIRoundTrip`：
  create 带 `wireAPI:"responses"` + `httpHeaders`，list 读回一致。
- **验证**：`go test ./api/contractimpl/ -run 'WireAPI' -v`
- **依赖** Task 3（DTO 读行字段）。

### Task 5 — 接线：行 → ProviderInput

- **行为**：一个 `wire_api: responses` 的会话回合真的走 `/responses`。
- **文件**：`api/contractimpl/provider.go`（create/update 传递两字段；`providerDTO` 回填）；
  `api/contractimpl/prompt.go:133`（`llm.ProviderInput` 加 `WireAPI`/`HTTPHeaders`）。
- **要点**：`http_headers` 列是 JSON 文本，解析失败按空处理并记一次 warn，不让回合因此失败。
- **测试**：`api/contractimpl` 里加一例，用 `httptest` 假中转站作 `baseURL`
  （`wire_api: responses` + `defaultModel`），建会话发一条 prompt，
  断言假站收到 `POST /responses`。若无此路径的可行宿主，退化为：
  抽出 `providerInputFromRow(row)` 纯函数并单测其映射，交付时说明原因。
- **验证**：`go test ./api/contractimpl/ -run 'Responses|Provider' -v`
- **依赖** Task 1、3、4。

### Task 6 — 生成客户端

- **行为**：`ui/packages/client` 的生成物含新字段。
- **文件（生成物，不手改）**：`ui/openapi.huma.json`、
  `ui/packages/client/src/heyapi/{types.gen.ts,sdk.gen.ts}`、
  `ui/packages/client/src/heyapi-adapter/routes.gen.ts`。
- **验证**：`cd ui && pnpm generate` 后 `git diff --stat` 只含上述文件的字段增量。
- **依赖** Task 4。

### Task 7 — UI 表单

- **行为**：openai 行的编辑框里有"接口协议"下拉（Chat Completions / Responses），
  以及"自定义请求头"的键值编辑；保存后回显。
- **文件**：`ui/packages/app/src/settings/providers/add-dialog.tsx`（`ProviderDraft`、store、提交体）；
  `ui/packages/app/src/settings/providers/providers.tsx`（回填）；
  `ui/packages/app/src/runtime/i18n/en.ts` + `zh.ts`（**两个文件都加**，按 AGENTS.md）。
- **验证**：`zsh -lic 'cd ui/packages/app && ./node_modules/.bin/tsc --noEmit'` 零错误；
  再用真浏览器确认下拉仅 openai 类型可见、保存后重开回显。
- **依赖** Task 6。

### Task 8 — 文档

- **行为**：新键有据可查。
- **文件**：`internal/skills/bundled/configure-coddy/SKILL.md`（providers 字段表加两行）；
  spec 的风险段补一条实测结论（若已打真实中转站）。
- **验证**：通读一致；无生成物。
- **依赖** Task 7。

## Review Focus（测试覆盖不到、按危害排序）

1. **真实中转站不接受 `include: ["reasoning.encrypted_content"]`** → 400。
   只有打真实端点能确认。降级路径：effort 为空时不发 reasoning 块。
2. **不同 Responses 实现的事件顺序差异**：`consumeResponsesStream` 是照 Codex/Kimi 写的，
   第三方中转站可能省略 `response.output_item.done` 或改 `sequence_number`。
   测试用的假服务端是我们自己写的，天然与实现同构，**测不出这个**。
3. **`http_headers` 覆盖 `Authorization`**：用户误配会把 api_key 顶掉或发出两个头。
   已有顺序约定，但没有在真实网关上验证。
4. **UI 只在 openai 类型可见**：非 openai 行残留的旧 `wireAPI` 值会不会被静默带上，
   取决于 Update 的"空值不覆盖"语义 —— 需要人工确认一次。
5. **AutoMigrate 对既有库**：新列加在已有 SQLite 上是否正常（预期是，GORM 加列）。
   基线里 `model/` 有测试，但没覆盖"旧库 + 新列"。

## 每任务的测试命令（sdd done 用）

| Task | 命令 |
|---|---|
| 1 | `PATH=/usr/local/go/bin:$PATH go test ./internal/llm/ -run 'Responses\|Chat'` |
| 2 | `PATH=/usr/local/go/bin:$PATH go test ./internal/llm/ -run 'Header'` |
| 3 | `PATH=/usr/local/go/bin:$PATH go test ./service/provider/ ./model/` |
| 4 | `PATH=/usr/local/go/bin:$PATH go test ./api/contractimpl/ -run 'WireAPI'` |
| 5 | `PATH=/usr/local/go/bin:$PATH go test ./api/contractimpl/ -run 'Responses\|Provider'` |
| 6 | `cd ui && pnpm generate` |
| 7 | `zsh -lic 'cd ui/packages/app && ./node_modules/.bin/tsc --noEmit'` |
| 8 | `PATH=/usr/local/go/bin:$PATH go build ./...` |

## 执行记录：与计划的偏离（2026-12-05）

1. **契约键名用 `headers`，不是 `httpHeaders`。** `contract.ProviderInfo` 本来就有一个未被使用的
   `Headers map[string]string`（`api/contract/schemas.go`），语义完全相同。复用它、不新增平行字段，
   所以 create/update 请求体也统一叫 `headers`。Task 6/7 按这个拼写走。
2. **chat 路径也应用 `HTTPHeaders`。** review 指出：字段对所有 openai 行可见，却只在 Responses 路径生效，
   等于存了一个静默无效的设置。现在两条路径一致（`internal/llm/openai.go`、`responses_openai.go`）。
3. **模型列表也带上行配置。** 中转站的 `/models` 和 `/responses` 通常要同一个头；不带就会 401，
   模型选择器为空。`listModels` 现在传 `WireAPI` + `HTTPHeaders`，`model_list.go` 应用同样的头。
4. **类型切换由服务端裁决。** 行从 openai 改成别的类型时，无条件清空 `wire_api` 与 `http_headers`，
   不再校验客户端回传的旧值——否则编辑器把读到的 `responses` 原样传回，类型就永远改不了。
5. **headers 的清除语义**：`nil` = 保持原值，`{}` = 清空。与同结构里 `SelectedModels *[]Model` 一致。

## 未修（Minor，已记入 ledger）

- 表头名只拦 CRLF；带空格/冒号的名字仍会交给 net/http 报错（值层面已拦）。
- `wire_api` 存的是原始字符串（`" Responses "` 能通过校验但原样落库）。
- `http_headers` 列解析失败静默按空处理，没有 warn。
- Responses 分支没接 `SupportedParameters` / `ServiceTier`，与 chat 分支存在设置差异。
- **Reasoning 整条链在 Web 路径上不可达**：`providerInputFromRow` 不设 `ReasoningEffort`/`MaxTokens`
  （DB 没有对应列，chat 路径同样如此），所以 effort 恒为 `""`，不发 reasoning 块，
  `decodeReasoningItems` 永不收到载体。provider 侧能力是完整且有测试的，但要真用起来需要
  "按行配置推理级别/token 预算"这个独立特性。
