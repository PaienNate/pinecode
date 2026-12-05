# Provider 余额与额度实施计划（DeepSeek / New API / GLM）

日期：2026-12-05
状态：待用户批准；尚未执行
基线：PineCode `53d10cb`
设计：`docs/superpowers/specs/2026-12-05-provider-balance-design.md`（v3）

## 目标与范围

在配置提供商时选择查询方式；侧边栏“余额与额度”入口打开当前 server 的账户列表。支持 DeepSeek 官方金额、New API/One API 兼容账户余额、GLM Coding Plan 国内个人版配额窗口。

不做：最紧急排序、当前模型联动、跨币种汇总/换汇、其他 Coding Plan、GLM 团队版、Z.ai 国际站、全套历史统计页。既有 OpenAI/DeepSeek 以外的推理适配器不删除。

GLM 使用固定 `https://open.bigmodel.cn/api/monitor/usage/quota/limit`，查询令牌独立显式填写，按 DSH 参考原样作为 Authorization。它不是新 LLM 类型，配置在现有 openai provider 上。参考协议未经真实账户验证；最终结果必须区分 fixture 验证与真实平台验证。

## 执行约定

- 本文为计划 gate，批准前不实施。批准后使用 feature worktree，不覆盖既有未跟踪文件；必要时将已批准 spec/plan 带入工作树。
- 同一时刻只执行一个任务；每项先写下述可观察行为测试，确认 RED 后 GREEN。
- 每项调用 `sdd start`，记住 base；测试通过后调用 `sdd done` 写 ledger；`sdd review` 后独立审查。无独立 reviewer 工具时报告不可用，不能自称完成独立审查。
- `sdd` 固定 plan 参数：`docs/superpowers/plans/2026-12-05-provider-balance.md`。
- 每个任务的 verify 命令列在下方。Go 命令在项目根用 `zsh -lic 'PATH=/usr/local/go/bin:$PATH ...'`；前端命令也用 zsh。长测试/构建后台执行并收集实际结果。
- 计划中的新文件/测试名称是预定名称，不表示已经存在。
- 不自行 merge、push 或启动未经批准的真实账户请求。

## Task 1：建立可复核基线和执行环境

**依赖：** 无。

**行为/边界：** 在实施前确认当前测试能力、HTTP 访问控制、迁移方式、浏览器入口；不修改生产代码。

**产物：** 在本计划的 SDD workspace 写 `baseline.md`，记录 commit、Go/Node/pnpm/Bun 版本、已有失败原文、测试日志路径、provider 路由实际权限边界。

**验证：**

```sh
zsh -lic 'PATH=/usr/local/go/bin:$PATH go test ./service/provider ./api/contract ./api/contractimpl'
zsh -lic 'cd ui/packages/app && ./node_modules/.bin/tsc --noEmit'
zsh -lic 'cd ui/packages/app && bun test --conditions=browser --only-failures --isolate --preload ../ui/test/solid-jsx.ts --preload ./happydom.ts ./src/usage/machine.test.ts'
```

**门槛：** Bun 当前缺失，需用户许可安装/使用匹配项目的测试环境后才执行前端测试；不改用未经验证的 runner。类型检查可能有旧失败，记录新的 HEAD 基线，不能使用旧文档的 177 数字。HTTP 路由权限若不足，明确限定受信本机部署；公网/多用户发布前需独立权限修复，不默认继承了不存在的认证。

**完成证明：** 基线文件与命令退出码齐全，可用测试确实能运行；环境阻塞标记 blocked，不拿一个成功的文件检查冒充测试通过。

## Task 2：余额配置持久化与秘密字段更新语义

**依赖：** Task 1。

**所有权：** `model/provider.go`；`service/provider/provider.go`；新增 `service/provider/balance_config.go`，扩展 `service/provider/provider_test.go`。沿 `model/db.go` 现有迁移机制，不另建账户表。

**实现行为：**

- provider 新增 `balance_config`（版本化非秘密 JSON）和 `balance_token`（独立秘密列）。Go 配置类型验证 off/deepseek/newapi/glm-coding 分支。
- DeepSeek 复用推理 Key；New API/GLM 仅使用显式专用 token。
- New API 独立 endpoint、userID、unit、quotaPerUnit；未确认单位保留 quota。比例必须正且有限。
- PATCH 使用字段存在性：缺省保留、显式关闭清理、token 空串清除；换来源清理旧 token，换 endpoint 要重新提交凭证。
- 不将配置混入 HTTPHeaders/ProviderInput；只修改余额不会请求模型列表。
- 禁用/删除与配置更改产生可供缓存比对的身份版本；保留既有推理行为。

**RED 验收测试：** `TestBalanceConfigRoundTrip`、`TestBalancePatchSemantics`、`TestBalanceAdapterSwitchClearsToken`、`TestBalanceEndpointChangeRequiresCredential`、`TestBalanceMigrationPreservesProvider`。使用旧结构建临时 SQLite 表并迁移，验证旧记录默认 off、API Key/模型保持不变。表驱动覆盖两种 LLM 类型与不支持类型切换。

**verify：** `go test ./service/provider ./model`

## Task 3：统一结果类型与受约束查询传输

**依赖：** Task 2。

**所有权：** 新建 `service/balance/types.go`、`transport.go`、`transport_test.go`、`amount.go`、`amount_test.go`。

**实现行为：**

- 结果为 balance/window 联合；金额是规范化十进制字符串，百分比为有限数，时间使用明确 UTC 值。
- amount 精确换算，未知与零分开；不因浮点误差生成错误余额。
- 固定官方 host 与配置的 New API endpoint，HTTPS、目标地址校验、禁止重定向携带凭证、10s 超时、1 MiB body 上限。
- 防止 DNS 解析后连接到另一个被禁止地址；连接时执行目标限制，不只检查 URL 字面量。
- 受控错误码（unauthorized/rate_limited/unavailable/invalid_response/invalid_config），不输出原始 body/header/token。

**RED 验收测试：** `TestTransportRejectsUnsafeTargets`、`TestTransportDoesNotFollowRedirects`、`TestTransportTimeoutAndBodyLimit`、`TestTransportRedactsSecrets`、`TestAmountNormalization`。使用 httptest 与可替换的内部 HTTP transport/resolver 测试依赖；不得为测试放宽生产 URL 校验或添加公开 bypass 参数。

**verify：** `go test ./service/balance -run 'Test(Transport|Amount)'`

## Task 4：DeepSeek 与 New API 金额适配器

**依赖：** Task 3。

**所有权：** 新建 `service/balance/deepseek.go`、`newapi.go`、对应 `_test.go` 和本包 `testdata` 脱敏 fixture。

**实现行为：**

- DeepSeek 固定官方路径、Bearer 推理 Key，保留多币种/金额分项和 is_available。
- New API 根地址正确保留子路径，独立控制台 token 与可选 New-Api-User；不继承 LLM headers。
- quota 必需，used_quota 可选；success=false/登录 HTML 不视为余额成功。
- 按显式比例、单位换算；原始 quota 模式不附货币；不把 quota+used_quota 冒充套餐上限。

**RED 验收测试：** `TestDeepSeekBalance`（多币种、0、负余额、缺失币种/金额、不可用账户）；`TestNewAPIBalance`（路径、headers、可配置比例、quota 模式、缺失字段、业务失败）；`TestAdapterCredentialsAreIsolated`（固定目的地与正确凭证，不混入 headers）。

**verify：** `go test ./service/balance -run 'Test(DeepSeek|NewAPI|AdapterCredentials)'`

## Task 5：GLM Coding Plan 个人版适配器

**依赖：** Task 3；按顺序在 Task 4 后执行。

**所有权：** 新建 `service/balance/glm.go`、`glm_test.go`、`testdata/glm-*.json`。如移植 DSH 代码片段，增加 `docs/third-party/dsh-balance-inquiry.txt` 保留 MIT 声明与来源 commit。

**实现行为：**

- 固定国内站配额 URL；Authorization 使用用户显式填写的 token 原值，不自动加 Bearer、生成 JWT 或用推理 key 回退。
- 解析 `data.level`、`limits[]` 的 TOKENS_LIMIT/CREDIT_LIMIT。
- 以 DSH 的已知映射 unit=3/6 作为 five_hour/weekly 初始规则，其他 unit 显示未知窗口，不按顺序猜测；保留重复 unit 的不同条目。
- 有效已用百分比必需；后端算剩余 `max(0,100-used)`；超过 100 保留事实，进度条只做视觉截断。
- 解析秒/毫秒 epoch 与带时区 ISO 的 nextResetTime；不猜无时区日期。重置时间缺失显示未知，过期不自动把额度归零。
- 空 limits、全是其他计量项、全无效百分比返回受控无可用窗口结果；局部坏数据保留有效窗口并附受控警告，不伪造 100% 剩余。

**RED 验收测试：**

- `TestGLMRequest`：确切 host/path/header、无 Bearer 自动拼接、token 不回显。
- `TestGLMWindows`：TOKENS_LIMIT、CREDIT_LIMIT、5h/weekly/unknown、重复窗口、0/100/超过100、缺失/负值/NaN/非数字、部分无效及空列表。
- `TestGLMResetTime`：秒/毫秒/ISO、缺失/无效/过期时间。
- `TestGLMFailure`：业务失败、缺 data、401/403/429、HTML。

**verify：** `go test ./service/balance -run 'TestGLM'`

**真实接口门槛：** fixture 依据参考源码而非已验证官方稳定契约；最后用用户合法配置验证令牌类型、unit 语义和时间单位。如不符，先加脱敏响应回归测试再改适配器，不悄悄加端点猜测。

## Task 6：服务级缓存与刷新协调器

**依赖：** Tasks 4–5。

**所有权：** 新建 `service/balance/manager.go`、`manager_test.go`。provider 读取依赖由服务注入，manager 随服务存活。

**实现行为：**

- 读取快照不产生上游请求；显式 refresh 发起有界查询。
- provider+配置/凭证身份隔离；同项并发合并、全局并发上限4、15s最短手动间隔、5min新鲜期。
- 429尊重 Retry-After（最大5min）；瞬时错误保留10min内成功值并标 stale；之后仅可标历史值，不当当前余额。
- 401/403清除可用旧值、停自动重试；配置更改或手动重试可恢复。
- 删除/禁用/凭证更改后的迟到响应不可覆盖新配置；单个请求取消不误取消其他订阅者仍需的合并任务。
- 用绝对时间返回 nextRefreshAt，前端遵守服务端节流；关闭服务时取消任务。

**RED 验收测试：** `TestManagerSnapshotDoesNotFetch`、`TestManagerCoalescesRefresh`、`TestManagerPacingAndBackoff`、`TestManagerStaleExpiry`、`TestManagerCredentialInvalidation`、`TestManagerDeleteDuringRefresh`、`TestManagerCancellation`。用包内时钟/调度依赖模拟时间，不靠长 sleep。

**verify：** `go test -race ./service/balance`

## Task 7：Go 权威契约、实际 handler 与生成客户端

**依赖：** Tasks 2、6。

**所有权：** `api/contract/ops_provider.go`、`schemas.go`、`unions.go`；新增 `api/contract/ops_provider_balance.go`；`api/contractimpl/provider.go`、`boot.go` 和新 `provider_balance.go`；契约/handler 测试；`api/api_bind.go` 生命周期接线；生成的 OpenAPI 与 client 文件。

**实现行为：**

- provider create/update 接受强类型 balance 与只写 balanceToken；list/create/update 只回 hasBalanceToken，不回新 token。
- `GET /api/provider/balances` → `provider.balance.list`，保留列表信封；`POST /api/provider/{providerID}/balance/refresh` → `provider.balance.refresh`。
- balance/window 使用 enum tag 与 oneOf，生成正确 TS 判别联合；快照状态和受控错误为明确枚举。
- list 返回全部当前 server 配置项，单项错误不使整页失败；refresh 未知ID返回404，不落零值 fallback。
- 列表GET不访问上游；刷新仅凭 providerID，不接受浏览器任意 URL 或明文 token。
- 明确访问控制测试边界：无权调用者不能触发查询或获取账户数据。若现有服务未启用对应认证，先解决部署/授权阻塞，再声称网络部署验收通过。

**RED 验收测试：** 新 `api/contractimpl/provider_balance_test.go` 覆盖 `TestProviderBalanceList`、`TestProviderBalanceRefresh`、`TestProviderBalanceSecrets`、`TestProviderBalanceNotFound` 及权限边界；扩展 `api/contract/register_test.go` 验证路由注册/联合结构。

**verify：**

```sh
go test ./api/contract ./api/contractimpl ./service/provider ./service/balance
zsh -lic 'cd ui && pnpm generate'
zsh -lic 'cd ui/packages/client && ./node_modules/.bin/tsc --noEmit'
```

生成后检查 namespace、单值解包/列表信封、空数组和 kind 字面量；不手改生成产物。已有类型错误按 Task 1 基线逐条对比。

## Task 8：提供商编辑器接入三种查询配置

**依赖：** Task 7。

**所有权：** `settings/providers/add-dialog.tsx`、`providers.tsx`；新 `settings/providers/balance-form.ts`、`balance-form.test.ts`；app `runtime/i18n/en.ts` / `zh.ts`。

**实现行为：**

- 查询方式 off/deepseek/newapi/glm-coding；保留现有 LLM 类型列表。
- 按适配器显示字段与提示；DeepSeek无需重复输入，New API显示地址/单位/比例/控制台token，GLM显示国内个人版说明和专用token。
- token 输入初始为空，hasBalanceToken 表示已保存；支持不改、替换、清除；来源/目的地变化显式清理或重新提交。
- 整体表单提交有效才保存；模型刷新对未完成的余额草稿保留原持久化配置，不悄悄覆盖；保存配置不自动查询余额。
- 新余额相关请求绑定所选 server 的 SDK，不扩散旧编辑器的全局 baseURL 模式。

**RED 验收测试：** `balance-form.test.ts` 通过真实请求体构造函数验证省略/清空/替换、来源切换、endpoint更改、模型刷新时保持原余额设置；不是源码字符串断言。若需要改变保存生命周期，扩展 owning machine 的回归测试而非添加旁路 boolean。

**verify：**

```sh
zsh -lic 'cd ui/packages/app && bun test --conditions=browser --only-failures --isolate --preload ../ui/test/solid-jsx.ts --preload ./happydom.ts ./src/settings/providers/balance-form.test.ts'
zsh -lic 'cd ui/packages/app && ./node_modules/.bin/tsc --noEmit'
```

浏览器验证保存后重开、model refresh路径、凭证不回显。Bun 环境未就绪不得标本项测试完成。

## Task 9：余额/窗口状态机与请求驱动

**依赖：** Task 7；按顺序在 Task 8 后执行。

**所有权：** 新 `ui/packages/app/src/balance/machine.ts`、`machine.test.ts`、`controller.ts`、`view.ts`、`view.test.ts`。

**实现行为：**

- server-scoped单一状态机，维护条目快照、刷新状态和attempt；列表读取、单项/全部刷新、隐藏、卸载和切换server均有显式事件。
- 打开弹窗读取快照并刷新首次/过期条目；每5min刷新可见弹窗，遵守 nextRefreshAt；隐藏/关闭停止定时器。
- 多个刷新动作去重，单个错误不抹掉其余数据；旧 server 或旧 attempt 响应丢弃。
- view 区分 balance/window；百分比/余额均不本地估算；reset时间到期只提示待刷新，不篡改配额。

**RED 验收测试：** machine回放首次打开、并发点击、单项失败、401、429、超时、关闭时返回、切换server后迟到、隐藏再显示；view表驱动覆盖多币种与GLM窗口、未知时间、过期历史值和零值。

**verify：**

```sh
zsh -lic 'cd ui/packages/app && bun test --conditions=browser --only-failures --isolate --preload ../ui/test/solid-jsx.ts --preload ./happydom.ts ./src/balance/machine.test.ts ./src/balance/view.test.ts'
```

## Task 10：侧栏入口与账户弹窗

**依赖：** Tasks 8–9。

**所有权：** 新 `balance/entry.tsx`、`dialog.tsx`（必要时局部CSS）；`shell/titlebar/titlebar.tsx`；两份 i18n。不改公共插件SDK、不重写usage/dialog。

**实现行为：**

- 独立的“余额与额度”入口，不受TitlebarItems非空条件限制；竖栏底部、横向布局、移动入口各有可达路径。
- 弹窗按配置顺序展示金额与GLM窗口；保持高度、Loader/错误提示、上次成功时间、单项/全部刷新、空态配置入口。
- GLM仅展示返回窗口，不把%渲染成USD；未知窗口/时间使用明确文案。
- 不联动当前模型/梯队，不排序、不求和。切换服务器关闭/重新定向弹窗遵循Task9状态，不串数据。
- 使用现有Dialog、滚动/字体/i18n规范，刷新不触发上层Suspense。

**验收：** 浏览器真实渲染：三种来源卡片同屏、GLM五小时/周与未知窗口、多币种、慢查询局部更新、无插件条目的侧栏、横向/移动布局、键盘打开/关闭、切server、无配置空态。通过网络日志确认隐藏/关闭后不继续轮询。

**verify：** Task9测试 + app tsc + `zsh -lic 'cd ui/packages/app && pnpm build'`；浏览器验收结果记录在SDD workspace `browser-verification.md`（操作/实际结果/证据路径）。

当前仓库没有 `ui/packages/app/e2e`，不引用不存在的keeper。用现有可用浏览器工具/CDP执行上述步骤；若建立自动浏览器脚本，只保存可复用的本功能验收脚本，不重建整套测试平台。构建通过不能代替浏览器证据。

## Task 11：回归、升级文档与真实 GLM 验证

**依赖：** Tasks 1–10。

**所有权：** 新 `docs/provider-balance.md`；必要的第三方声明；SDD workspace中的回归与真实接口验证记录，不新增无关重构。

**内容：**

- 文档说明三种查询、凭证来源/只写语义、New API单位比例、GLM国内个人版限制、自动迁移关闭时升级步骤、轮询/错误及“账户余额不是会话扣费”。
- 核对spec所有17条验收与Task5 GLM案例的证据；未完成项不关闭。
- 使用用户自行填写的有效GLM凭证验证查询头、window unit、重置时间和UI；不在聊天、fixture或日志保存凭证。DeepSeek/New API也区分fixture验证和真实验证。
- 实测不可用时清楚标“GLM实现已通过模拟测试，真实账户未验证”，不声称已验证可用。
- 对更改的 Go 文件 gofmt，使用IDE build_project检验；不得静默关闭检查。

**verify：**

```sh
go test -race ./service/balance ./service/provider ./api/contractimpl
go test ./...
zsh -lic 'cd ui && pnpm generate'
zsh -lic 'cd ui/packages/app && ./node_modules/.bin/tsc --noEmit'
zsh -lic 'cd ui/packages/app && bun test --conditions=browser --only-failures --isolate --preload ../ui/test/solid-jsx.ts --preload ./happydom.ts ./src'
zsh -lic 'cd ui/packages/app && pnpm build'
git diff --check
```

client及其他被生成类型影响的包也跑本地tsc；有既有失败时按文件/错误内容对比基线。Go改动按项目约定在获准的运行实例重建并验证 `/api/info` 与余额接口；不擅自替换用户工作中的服务。

最终列出 focused/full/浏览器/真实接口各自结果，缺失或失败不可计为通过。提供保留分支/合并/推送选项，等待用户决定。

## Review Focus（测试之外仍需独立审查）

1. **凭证外泄**：GLM原始Authorization、New API控制台token是否误用LLM headers；跨域重定向/DNS重绑定/错误体/DTO/日志是否泄漏；endpoint更改是否继续发旧token。
2. **部署权限**：查询/刷新路由是否继承真正可验证的访问控制；同一DB的全局provider是否被误认为有租户隔离。不能把出站SSRF控制等同于入站认证。
3. **GLM真实协议偏差**：参考实现的unit映射、percentage口径、Authorization形式是否仍适用于真实账户；fixture只能证明解析设计，不能证明平台契约。
4. **金额语义**：New API显示单位/比例是否错误伪装人民币，深度精度/大值是否舍入，未知是否被当0；账户总余额是否被当API Key额度。
5. **竞态与生命周期**：配置更改、删除、server切换与慢请求同时发生时有无旧数据复活；coalesced请求被单个请求取消时是否误伤其他用户。
6. **老数据兼容**：关闭自动迁移时部署是否能升级，旧provider是否被自动启用查询，PATCH缺省/空值是否混淆。
7. **UI接入**：footer条件、横向/移动分支和没有当前会话时是否可达；背景定时器、Suspense闪白与跨server缓存是否遗漏。
8. **覆盖诚实性**：无Bun、无真实凭证、无独立reviewer时必须披露；不得以tsc/build通过替代对应行为验收。

## 需求覆盖检查

| 设计内容 | 任务 |
|---|---|
| 旧库兼容、provider字段、专用凭证 | 1、2、7、8 |
| 出站安全、脱敏、十进制金额 | 3、4、7 |
| DeepSeek / New API | 4 |
| GLM窗口、凭证、重置时间 | 5、9、10、11 |
| 缓存/退避/失效/并发 | 6、9 |
| Go契约与客户端生成 | 7 |
| provider表单、模型刷新路径 | 8 |
| 侧栏、多布局、空态、局部错误 | 9、10 |
| 多服务隔离 | 7、8、9、10 |
| 文档、许可、全套验证 | 5、11 |

计划批准即采用上述默认范围；如用户实际使用GLM团队版或Z.ai，先修订Task5的地址与鉴权边界，不在实施中自行扩大。
