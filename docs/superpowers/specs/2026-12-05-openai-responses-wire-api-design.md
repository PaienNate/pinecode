# OpenAI Responses 协议支持（openai 行 + wire_api 开关）

日期：2026-12-05
状态：待用户确认

## 用户可见结果

一个 `type: openai` 的 provider 行可以声明 `wire_api: responses`。声明后，该行的对话请求走
`POST {base}/responses`（OpenAI Responses 协议），而不是现在的 `POST {base}/chat/completions`。

适用对象：

- OpenAI 官方 `api.openai.com`
- 任何实现了 Responses 的中转站（用户手上是 `http://42.192.94.176:5002` 这类）

流式文本、工具调用、推理摘要、token 用量统计的行为与现有 chat 路径保持一致，上层
（piagent 循环、SSE 事件、时间线）不需要任何改动。

## 非目标

1. **不动 `codex` 类型**。用户明确：暂时放着。
2. 不支持 Responses 的有状态会话（`store: true`、`previous_response_id`）。一律 `store: false`
   + 加密推理回放，与 codex CLI 的 `disable_response_storage = true` 同档。
3. 不支持 Anthropic / Google 的同类开关，也不动 `deepseek`、`neuraldeep`、`opencode`、`kimi`。
4. 不改模型列表逻辑。中转站没有 `/models` 时行为维持现状（行仍可保存，模型靠手选/默认。
   见 `service/provider.Create` 的容错）。
5. 不改 `internal/config` 的 YAML `providers[]` 层，除非实现中发现它与活动路径共用代码。

## 侦察结论（决定设计的事实）

### 这个项目有两层 provider 配置

| 层 | 位置 | 谁在用 |
|---|---|---|
| YAML `providers[]` | `internal/config/providers.go`、`ResolveLLM` | coddy 移植代码（`internal/config`、部分 `internal/llm`） |
| SQLite `provider` 表 | `model.ProviderModel`、`service/provider`、`api/contract/ops_provider.go` | **Web 会话实际使用的路径** |

证据：`api/contractimpl/prompt.go:133` 直接用 DB 行构造
`llm.NewProvider(llm.ProviderInput{Name, Type, Model, APIKey, BaseURL})`；
`config.ResolveLLM` 目前在全仓库没有调用方。

**结论：开关必须落在 DB 层**，否则 UI 改了不生效。只加 YAML 字段等于交付一个死配置。

### 已有可复用的协议实现

`internal/llm/responses_stream.go` 已经是协议通用、不含 ChatGPT 特有逻辑的：

- `buildResponsesParams(model, effort, decodeReasoning, messages, tools)` — 请求体组装
- `consumeResponsesStream(stream, onChunk, label, encodeReasoning)` — 事件流消费

且它固定发送 `Store: false` + `Include: ["reasoning.encrypted_content"]`
（`responses_stream.go:84,98`），正是 `disable_response_storage = true` 那一档要求的形状。

### 契约是唯一权威

`api/contract` 手写，TS 客户端由 `cd ui && pnpm generate` 生成。新增字段必须走：
contract → dump-openapi → heyapi → gen-adapter，不许手改生成物。

## 方案对比

### A. `openai` 行加 `wire_api` 字段（选定）

- 与 codex CLI 的 `[model_providers.*] wire_api` 形状一致，用户已有心智模型。
- 直接继承 openai 行现有的 `apiKey`、`baseURL`、`enabled`、模型选择、用量面板。
- 缺点：`internal/llm/openai.go` 多一个分派点。

### B. 新 provider type `openai_responses`

- 隔离更干净，但 contract/UI 的 provider 类型下拉要加一项，且 `apiKey`/`baseURL` 之外的
  字段（proxy、timeout、用量）在 DB 层本来就不存在，没有"复制"成本问题。
- 缺点：与 codex CLI 形状不一致；用户表达的是"给 openai 加支持"，不是"加一个新类型"。

### C. 复用 `codex` 类型 + 放开 `api_base` 与 `api_key`

- 拒绝。`codex` 类型的语义就是 ChatGPT 订阅额度，混入 bearer key 会把两条认证路径缠在一起，
  而且用户明确说 codex 暂时不动。

选 **A**。

## 字段设计

`wireAPI`（Go `WireAPI string`，JSON `wireAPI`）：

- 空字符串或 `chat` → 现状，`/chat/completions`
- `responses` → 新路径，`/responses`
- 其它值 → 配置校验拒绝（避免静默无效）
- 非 `openai` 类型给了非空值 → 校验拒绝（同上）

存放在 `model.ProviderModel`（GORM 新列 `wire_api`，AutoMigrate 自动加，旧库安全）。

## 实现要点

1. **新文件 `internal/llm/responses_openai.go`**：`openAIResponsesProvider` 实现 `Provider`。
2. **认证**：`api_key` → `Authorization: Bearer`。无 key 时不发（本地中转站可能不需要）。
3. **base URL**：沿用行里配的 `BaseURL`，空则 `https://api.openai.com/v1`。
4. **请求体**：`buildResponsesParams`，`MaxOutputTokens` 取行的 max tokens，
   `Temperature`/`TopP` 遵循现有 `tempSet`/`topP` 语义。
5. **reasoning effort 映射**：`off` → 空串（完全不发 reasoning 块，从而不请求加密内容）；
   其余（`minimal`/`low`/`medium`/`high`）原样透传。不套用 Qwen/DeepSeek 的特例。
6. **reasoning 载体**：`Message.ReasoningSignature` 存
   `{"wire":"openai_responses","model":...,"items":[...]}`，读回时校验 model 一致，
   防止换模型后串味（照 `kimiResponsesCarrier` 的做法）。
7. **分派点**：`internal/llm/provider.go` 的 `openai` 分支按 `p.WireAPI` 选择实现；
   `ProviderInput` 加 `WireAPI`。
8. **透传链**：`api/contract/ops_provider.go`（create/update body + 响应体）→
   `service/provider.Input` 与 `Create`/`Update` → `contractimpl` 读到值 →
   `llm.ProviderInput`。UI 表单加一个选择项（仅 openai 类型可见）。
9. **不依赖 `/models`**：responses 行的模型列表维持 `service/provider` 现有行为，不新增依赖。

## 验收标准（测试要编码的）

1. 一个 `httptest` 假 Responses 服务端：`wire_api: responses` 的行发出 `POST /responses`，
   请求体含 `model`、`input`（system → `instructions`）、`store: false`、`tools`。
2. 同一个服务端下，`wire_api` 空的行仍然打 `/chat/completions`（回归保护）。
3. SSE 流文本增量、`function_call` 项、`response.completed` 终态被正确转成
   `StreamChunk` 与 `Response`（含 `ToolCalls` 与 `StopReason`）。
4. 用量映射：`input_tokens` / `output_tokens` / `input_tokens_details.cached_tokens` /
   `output_tokens_details.reasoning_tokens` 落到 `Response` 对应字段。
5. 多轮：上一轮 assistant 消息里的加密 reasoning item 在下一轮请求中被原样带回。
6. 校验：非法 `wire_api` 值、非 openai 类型带非空 `wire_api`，均被拒绝。
7. `store: true` 的输入不会被发送（永远是 `false`）。

## 风险与未覆盖

按危害从高到低：

1. **中转站可能不接受 `include: ["reasoning.encrypted_content"]`**，返回 400。
   只有打真实端点才能确认。缓解：effort 为空时不发 reasoning 块（也就没有该 include）。
2. **中转站可能不实现 `/models`**，模型列表为空 → UI 里选不到模型。缓解：`service/provider`
   已有容错，行仍可保存；用户可用 `defaultModel` 手填。
3. **`internal/llm` 目前 0 个测试文件**（`internal/llm/*_test.go` 为空，
   `service/provider` 也无测试）。本特性要建立该包第一个 httptest 用例，
   测试基建本身是工作量的一部分。
4. 中转站若把 `/responses` 挂在子路径（如 `http://host:5002/v1`），用户需要把 `baseURL`
   填到该前缀；不做自动嗅探。

## 阻塞问题

见提交给用户的提问：自定义 `http_headers` 是否纳入本次范围。
