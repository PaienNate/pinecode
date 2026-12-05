# Provider 余额与额度：修订设计 v3（含 GLM Coding Plan）

日期：2026-12-05
状态：按用户要求进入计划阶段；新增 GLM 边界随计划确认，仅设计，未实施

本版替代本文件 v1。用户已明确：配置 LLM 提供商时配置查询方式；主要使用 OpenAI 兼容中转与 DeepSeek 官方；侧边栏底部一个入口加余额弹窗；不需要“最紧急”排序。

## 1. 核对基线与证据

- PineCode 本地 HEAD：`53d10cb`。检查时没有 tracked 源码修改；有既有未跟踪文档和目录，未修改它们。
- DSH 参考：`/tmp/dsh-balance-inquiry`，本地提交 `fdf722e`，0.7.0。未重新 fetch，不宣称这是远端最新版本。
- Coddy 参考：`/home/pinenut/GolandProjects/coddy-agent`，本地提交 `1ab386d1`。
- 本次依据源码和本地文档分析，没有携带真实凭证查询上游，未验证用户实际中转站接口。
- 两次公开协议搜索未得到相关结果，不将搜索结果作为协议证据。

### 当前实际链路

`settings/providers/add-dialog.tsx` → `api/contract/ops_provider.go` → `api/contractimpl/provider.go` → `service/provider/provider.go` → `model.ProviderModel`（数据库）。

不是修改 `internal/config/providers.go` 的 YAML 配置就能接上 UI。

关键事实：

1. `providerDTO` 当前回传 `APIKey`，`SettingsProviders.openEdit` 将其传入编辑器。因此“当前密钥不出后端”不成立。
2. `provider.Update` 多个字符串字段采用“非空才更新”，直接照搬会导致新凭证无法清空、来源无法关闭。
3. `HTTPHeaders` 会由 `providerInputFromRow` 和模型列表请求传给 LLM。不能把余额查询的控制台令牌或用户 ID 塞到这里。
4. 编辑器“刷新模型”会先保存 provider；新增余额配置不能阻塞这条路径或悄悄发送未完成的余额设置。
5. `experimental.usage.limits` 仍只有契约、没有对应业务分支。其模型是 OpenCode Console 的工作区预算和 Go 配额，不是通用供应商余额模型。
6. `modelDTO` 当前返回空 `Cost` 列表。`internal/statistics` 的 USD 估算存在，不代表页面所有成本链路已经可用，更不代表真实扣费正确。
7. `titlebar.tsx` 的 `vertical-tabs-footer` 在 `titlebarItems.ids().length > 0` 条件里；横向布局走另一分支。不能只往旧行号塞组件，否则可能完全不可见。
8. `runtime/server/client.tsx` 已有按 server scope 管理的 SDK。新增余额查询不能建立一个永久绑定启动地址的独立客户端。
9. Coddy 的实际统计页在 `external/ui/src/ui/statistics/StatisticsView.tsx`，其中 `ProviderLimits.tsx` 查询 `/coddy/providers/usage`，与页面中的 `costUsd` 历史统计分开。它提供分供应商展示、手动刷新、可见时轮询、错误保留旧值等参考，不应整页照搬。

## 2. 旧方案的不足及修正

| v1 判断/遗漏 | 修正 |
|---|---|
| OpenAI 兼容中转 = New API 余额接口 | 推理协议与账户查询协议独立。首版只实现 New API / One API 兼容账户查询，不声称支持所有中转 |
| quota / 500000 一律标 CNY | DSH 本身就允许配置比例和 unit。500000 是它的默认比例，不是每个站点“一元人民币”的保证；必须保留配置 |
| 所有来源 token 留空就回退推理 API Key | 仅 DeepSeek 官方复用其推理 Key；New API 必须独立控制台访问令牌，不自动拿 sk-key 尝试 |
| `{LLM baseURL}/api/user/self` | 推理地址常带 `/v1`，控制台域名/子路径也可能不同；使用独立查询根地址 |
| 余额只需三列 | 漏了查询地址、单位、比例、token 清空与已保存状态；不能以少加列为目标牺牲语义 |
| 声称密钥不出后端 | 改为“新余额令牌不通过读取接口回显，不进入推理请求/缓存键/日志”；既有 API Key 回显是独立问题 |
| 比较 DSH 与 Coddy 模型孰优 | DSH 支持金额和百分比；Coddy 用结构化窗口和钱包，各有用途。不能凭函数数、类型数量判断质量或工时 |
| 强制侧栏跟随当前 provider | 用户只明确不要紧急排序，未要求联动。当前会话、草稿、首页及梯队选择会引入额外语义；首版不做 |
| 照抄 Coddy 20s TTL / 15s floor | 缓存参数按余额刷新需求选；参考其去重、失效和退避语义，不机械复制数值 |
| 将上游错误体截 200 字符返回 | 截断不等于脱敏。返回受控错误码/文案，不能把令牌、请求头或原始响应直接透出 |
| 认为加字段自动迁移就一定安全 | AutoMigrate 受开关控制；需旧库迁移测试和关闭自动迁移时的升级说明 |
| 让用户决定三列还是两列、插件还是组件 | 属于实现选择，方案自行给出理由，无需用户决策 |
| 测试命令未经核对 | 当前 Node v24.14.0、pnpm 10.27.0 可用，Bun 不在 PATH；不能把 pnpm test 当成可用替代 |

## 3. 产品范围

### 3.1 供应商设置

保留现有所有 LLM 类型，不删除其他推理适配器。本期只为 `openai`、`deepseek` 类型开放余额配置。

新增独立的“余额查询”区：

- 不查询（既有 provider 默认值，升级不自动访问外部站点）。
- DeepSeek 官方余额。
- New API / One API 兼容账户余额。
- GLM Coding Plan（智谱国内站个人版）。

此处选择的是查询适配器，不是模型名称，也不是把 `openai` 类型重新定义为 New API。

DeepSeek 官方：显式选择后使用该 provider 的推理 API Key，只请求固定官方域名。对自定义/中转推理地址给出明确提示，不能自动推断它就是官方账户。

New API：填写查询站点根地址、专用访问令牌、用户 ID（按站点要求）、余额单位与每单位 quota。帮助文案明确“不是推理 API Key”。

- 可提供 500000 的比例建议值，但保存前必须明确单位。
- 未确认货币单位时显示原始 quota，而不是默认贴 CNY 标签。
- 单位支持 CNY / USD / credits / quota；credits 不是法币。
- 查询配置有效不代表远端凭证有效；保存与联网查询分离。保存后用户可手动查询验证。

GLM：在现有 OpenAI 兼容 provider 上选择 `glm-coding`，独立填写智谱配额接口访问令牌。它可以与推理凭证取值相同，但必须由用户明确填写，不自动将中转 Key 发往智谱。固定国内官方查询地址，不从推理 Base URL 猜站点。首版不含 Z.ai 国际站及组织/项目鉴权的团队版。

### 3.2 侧栏入口与弹窗

推荐首版入口固定显示“余额与额度”，可附已配置数量；不展示某家金额、不做紧急度排序、不绑定当前模型、不跨账户求和。

点击打开当前 server 的弹窗：

- 每个配置了查询的 provider 一张卡，保持 provider 列表顺序。
- 名称、查询方式、账户余额及单位、上次成功时间、刷新结果。
- DeepSeek 返回多个币种时一张卡展示多条，不能取第一条或换汇合并。
- GLM 卡片展示接口实际返回的配额窗口：已用/剩余百分比、重置时间和可用套餐名称；不显示货币符号，不承诺每个账户都有五小时和周窗口。
- 未配置时显示空态和“配置提供商”入口，不能让用户找不到功能。
- 禁用的 provider 显示已停用，不轮询；单个账户出错不遮蔽其他卡片。
- 每卡刷新、全部刷新；请求中保留卡片高度和旧数据。
- 桌面竖向栏底部挂独立入口，不受插件条目数量条件限制；横向布局及移动端提供同一功能的可见入口，复用同一状态与弹窗。

如果以后需要入口显示具体数额，另加用户手动固定 provider 的能力；不在本期引入自动选择规则。

### 3.3 本期不做

- 任意 OpenAI 兼容站点的通用余额协议、自动试探多个端点。
- 除 GLM 国内个人版之外的 Coding Plan 厂商、GLM 团队版、Z.ai 国际站及任意 JS 提取脚本。
- 原有 USD 成本的人民币换算、会话实际扣费推导。
- Coddy 全套历史统计页、ACP/SSE 管理层、DSH 的 Cordis/React 运行时。
- 全局改造既有 provider API Key 的回显行为（列为独立安全事项，不夸大本期安全覆盖）。

本期加入 GLM 的结构化窗口结果，不为其他厂商预造适配器。

## 4. 方案选择

A. **原生功能，配置附着 provider（推荐）**：延续 DB → service → contract → Solid 链路。后端移植 DSH 三种查询的协议语义，参考 Coddy 调度与展示，不依赖其运行时。

B. 原封装入 DSH 插件：需要 React/Cordis/Node 宿主及双份凭证管理，与现有 Go/Solid 边界冲突，否决。

C. 完整引入 Coddy 统计页：引入节点聚合、历史统计及额外协议，超出本期余额需求，否决。

### 4.1 存储与更新

建议 `provider` 表增加两个独立字段：

- `balance_config`：JSON，保存经过服务端验证的非秘密结构（版本、adapter、endpoint、userID、unit、quotaPerUnit）。
- `balance_token`：专用 New API 或 GLM 令牌，沿用当前 DB 安全边界；不伪称已加密。

理由：适配器相关配置作为一个整体验证/替换，避免多套可选列的组合失效；与现有 JSON 列惯例一致。JSON 在 Go/契约层是强类型，不是任意字典。

公开读取对象包含 `balance` 与 `hasBalanceToken`，不含 `balanceToken`。

更新语义：

- `balance` 缺省：不修改；显式 adapter=off：关闭查询并清理专用余额配置/令牌。
- 专用 token 缺省：保留；非空：替换；空串：显式清除，必须保留指针/字段存在性，不能过早 dereference。
- 改 adapter 清理旧来源凭证；改到不支持余额的 LLM 类型清理余额配置并在 UI 明示。
- endpoint 改变时不能无提示把原令牌发送到新站；要求重新确认/提交专用 token。
- 修改配置、推理 Key（DeepSeek）、停用或删除 provider 后失效缓存，拒绝旧请求迟到结果。
- 余额配置不进入 `providerInputFromRow`、模型列表 headers 或普通 LLM 请求。
- 模型刷新保存路径只提交已完成且有效的余额设置，不因尚未配置余额而阻塞模型列表。

### 4.2 查询适配器

DeepSeek：

- 固定 `GET https://api.deepseek.com/user/balance`。
- 读取 `is_available` 和 `balance_infos[]`，保留服务端币种、total/granted/topped-up 中实际存在的字段。
- 金额字符串严格解析；缺失、非数字、无效币种不是零。
- `is_available=false` 与“请求失败”分开表达，不把账户不足当网络错误。

New API：

- 独立配置的站点根地址 + `/api/user/self`，保留合法子路径，不在推理 `/v1` 后拼接。
- 仅发送该适配器自己的 Authorization 与可选 New-Api-User，绝不混入 LLM headers。
- 同时检查 HTTP 状态、业务 `success`、必需 `data.quota`；即使存在 used_quota，缺失 quota 也不能伪造余额 0。
- 已确认单位时按配置比例做十进制定点/高精度转换，不在前端计算。
- 使用量只展示实际存在的字段；`quota + used_quota` 不命名为“套餐总额度”或“累计充值”。
- 明确显示账户级余额，并非某一个 API Key 的可用额度，也不是本项目独占消耗。

返回金额采用规范化十进制字符串，保留未知值与零的区别；UI 仅做本地化格式化。不同账户/币种不相加。

GLM Coding Plan（依据本地 DSH `cpQueryZhipu` / `cpParseZhipuTokenTiers`，未经真实账户验证）：

- 固定 `GET https://open.bigmodel.cn/api/monitor/usage/quota/limit`，`Authorization` 为用户填写的令牌原值；不自动添加 Bearer，不做 JWT 换取或 Cookie 登录。
- 检查 HTTP 与业务失败，解析 `data.level`（可选）及 `data.limits[]` 中的 `TOKENS_LIMIT` / `CREDIT_LIMIT`。
- `percentage` 必须是可解析的有限非负数，缺失不能默认为 0。保留超过 100 的已用值，剩余由后端计算为 `max(0, 100-usedPercent)`，仅进度条视觉宽度截到 0–100。
- 参考实现将 `unit=3` 标为五小时、`unit=6` 标为周窗口。以此作首版已知映射，并通过脱敏真实响应核验；未知 unit 使用通用窗口标签并保留源标识，不按顺序或重置时间猜窗口类型。
- 多个同类型或同 unit 条目不能静默合并/丢弃。保留稳定条目标识与源顺序；业务类型不明确的其他条目不冒充 Coding Plan 配额。
- `nextResetTime` 统一为 UTC 时间：明确支持秒/毫秒时间戳及带时区 ISO 字符串；缺失/无法解析显示“未知”，不能填当前时间。重置时间已过不本地伪造额度恢复。
- 仅有不支持的条目或空窗口时返回“未返回可用配额窗口”；单个无效条目产生受控警告，其余有效窗口可显示；不能生成虚假的“剩余 100%”。

公开结果 `entries` 使用带字面量判别器的联合：

- `kind=balance`：条目标识、十进制金额字符串、unit、可选 used/granted/toppedUp。
- `kind=window`：条目标识、业务类型、窗口类型（five_hour/weekly/unknown）、usedPercent、remainingPercent、可选 resetsAt/sourceUnit。

用 Go 契约注册联合并生成 TS 窄化类型；重置时间必须是结构化字段，不沿用 DSH 的通用 `extra`。不同 kind 共用查询状态、缓存、错误与展示容器，不共用货币格式器。

### 4.3 后端服务与接口

建议新建 `service/balance`：适配器、规范化结果、缓存协调器；复用 `service/provider` 读取已配置行。协调器通过 `contractimpl.Deps` 注入，实例随服务生命周期存在，不是每次请求重建。

新契约以 provider 为边界：

- `GET /api/provider/balances`，operationId `provider.balance.list`：当前 server 的配置状态与缓存快照，不在 GET 中无界扇出上游请求。
- `POST /api/provider/{providerID}/balance/refresh`，operationId `provider.balance.refresh`：查询一个 provider，受服务端节流和并发合并约束。

两个路由明确注册和实现，不让 dispatcher 的零值 fallback 冒充成功。生成客户端 namespace 与单值/列表信封沿现有规则验证。

结果区分：off / unqueried / ready / stale / error / disabled，包含 providerID、adapter、entries、lastSuccessAt、lastAttemptAt、nextRefreshAt，以及受控 error code。配置错误、鉴权失败、限流、超时、无效响应均有独立可展示结果。

OpenCode Console 的 `experimental.usage.limits` 原样保留；不把账户余额冒充工作区预算。

### 4.4 刷新、安全与缓存

建议首版默认：

- 弹窗打开时读取快照；首次/超过 5 分钟的条目执行查询；可见弹窗每 5 分钟刷新，关闭/页面隐藏后停止定时任务。
- 手动刷新最短 15 秒；服务端按 provider+配置身份合并并发，限制全局并发（例如 4），每次请求总超时 10 秒、限制响应体（例如 1 MiB）。
- 网络/5xx/429：短暂保留旧值并显示“上次成功”，10 分钟后不得作为当前余额展示；429 尊重 Retry-After 并设合理上限。
- 401/403：清理可用快照，停止自动重试；配置更改或用户手动刷新后可重试。
- 绝不把未知、失败、未查询渲染成 0；旧结果只可标明为历史值。
- 缓存身份使用配置和凭证的摘要，不含明文；不是只按 model 名或 provider type 做键。删除/修改通过版本检查丢弃迟到结果。
- 使用 HTTPS；URL 禁止 userinfo、片段，明确拒绝非预期重定向，不转发凭证到新 origin。
- 自定义查询地址不是通用 HTTP 代理：校验解析后的目标地址，阻止元数据/私网探测；内网站点若需要支持，应以显式受信设置另行设计，不能靠 localhost 例外悄悄开放。
- 对外错误不直接拼接原始 body；日志、trace 与响应均不得带 token/Authorization。
- 余额路由及专用 token 写入沿当前 provider 的受信服务边界接入，并在实施前验证实际权限策略。当前契约注册处未体现独立的 provider 访问控制，不能未经端到端验证声称已完成鉴权或适合公网暴露。

### 4.5 前端边界

- 在 app 新建原生余额模块与独立 footer entry/dialog，不引入 React、不改公共 TitlebarItem SDK。
- 弹窗属于所选 server，不从当前模型/对话梯队推导账户；首页、草稿和会话都能打开。
- 查询复用当前 server scope SDK/传输；缓存按 server + provider 隔离。切换 server 后旧响应不能覆盖新列表。
- 生命周期用纯 transition 状态机，驱动层处理请求/AbortController/定时器，卸载清理。
- 不读刷新中的 resource 导致整页 Suspense；保留上次卡片，使用 Loader 而非 AI 工作 Spinner。
- 中英文文案同步；配置与成功查询严格分开提示。

## 5. 验收场景（后续测试依据）

1. 老 provider 迁移后仍可推理，余额默认 off；未开启不产生上游请求。
2. 两种 LLM 类型可分别选择查询适配器；其他现有类型和协议不受影响。
3. 保存/重开、未传字段保留、显式清除 token、关闭来源、切换类型都有确定结果。
4. 新 token 不出现在 create/update/list/balance 响应及日志，不进入 LLM 请求；输入它的编辑器除外。
5. DeepSeek 多币种、字符串小数、0、负值、is_available=false、缺字段分别正确处理。
6. New API 独立控制台地址可不同于 `/v1` 推理地址；比例和单位决定数值，未经确认时保留 quota，不假装 CNY。
7. New API 缺 quota、success=false、HTML 登录页、401/403/429/5xx、超时和超大响应均不能成为成功零余额。
8. 多窗口并发刷新只有一次上游请求；缓存时限、退避、手动刷新、凭证更换与删除后的迟到结果得到验证。
9. 出站地址验证与重定向不得泄漏凭证；错误响应脱敏；部署访问控制作为独立检查项记录。
10. 当前 server 的所有配置项稳定展示；单条失败不影响其他条目，多个币种不汇总。
11. 无插件条目的竖向侧栏、横向布局、移动入口均能打开弹窗；无配置时能去配置。
12. 切换 server、关闭弹窗/隐藏页面、快速重复刷新不会串数据或保留轮询；刷新不闪白、不重置页面。
13. 刷新模型的保存路径与余额设置兼容；修改余额不额外请求模型列表或消耗推理 token。
14. GLM 使用专用令牌和固定国内地址；Authorization 按协议发送，切换来源不复用旧控制台令牌。
15. GLM 五小时/周/未知窗口、重复 unit、超额、0%、100%、缺失或无效百分比、空 limits、业务失败均有独立验收；失败不显示 100% 剩余。
16. GLM 重置时间的秒/毫秒/带时区 ISO、缺失和过期情况正确展示；刷新和本地倒计时不改变上游配额事实。
17. 金额和 GLM 窗口同屏显示，窗口没有美元符号；任一来源失败不清空其他来源卡片。

## 6. 后续实施顺序（不是已批准的执行计划）

1. provider 余额配置/凭证更新语义及迁移；扩展现有 service/provider 测试。
2. 三个适配器的 httptest fixture 与错误/地址安全测试，GLM 单独一个任务。
3. 后端缓存协调器、契约及生成客户端；HTTP 层验证不是空壳响应。
4. provider 编辑器、稳定侧栏入口、弹窗与状态机。
5. 浏览器多布局/多服务验证及回归。

用户已要求加入 GLM 并出计划。正式计划见 `docs/superpowers/plans/2026-12-05-provider-balance.md`；新增边界随该计划确认，不在本轮实现代码。

## 7. 验证限制与交付要求

- Go：后续跑 `go test ./service/provider ./service/balance ./api/contract ./api/contractimpl`、关键并发用 `-race`，再跑 `go test ./...` 并如实报告失败。
- 生成：`zsh -lic 'cd ui && pnpm generate'`，不手改生成文件。
- UI：各相关包本地 tsc、app 构建、浏览器真实渲染与接口证据。
- `docs/tsc-baseline.md` 的 177 个错误基于旧提交 `1de25b4`，不代表当前 HEAD。实施前重新捕获基线，比较错误原文与位置而非计数。
- app 测试脚本使用 Bun；本次核对 Bun 不在 PATH。执行阶段需提供可用的测试环境或明确说明未运行，不能用类型检查冒充行为测试。
- 使用 httptest 假上游的浏览器验收不能冒充真实账户查询；真实厂商验收需用户提供合法配置，不读或传播其密钥。
- 如移植 DSH 的实现/测试片段，检查并保留其 MIT 版权与许可声明。
- 本轮仅修订文档，未进行功能构建、自动测试或带凭证的实时查询。

## 8. 待确认的产品边界

建议确认本版范围：**provider 内配置；DeepSeek 官方 + New API/One API 兼容账户查询 + GLM 国内个人版 Coding Plan 配额；稳定“余额与额度”入口；弹窗列全部；不联动模型、不排序、不换汇。**

“中转”若是自建专用接口而非上述协议，本版会明确不支持；后续根据真实的脱敏响应和鉴权方式加适配器，不要求提交密钥。
