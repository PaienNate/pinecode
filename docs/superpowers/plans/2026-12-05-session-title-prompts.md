# PineCode 会话执行、梯队与提示词实施计划

规格：`docs/superpowers/specs/2026-12-05-session-title-prompts-design.md`。所有用 Go、pnpm 的命令从本工作树在 zsh 登录环境执行。产品库不作为测试库；不在产品会话执行验收任务。

## Bug note：证据与范围

线上旧构建使用 deepseek-flash 负责人、ernie-5.5-flash-preview 成员。对照实验：不中断，63.37 秒成功且有产物；请求端 18 秒断开，子会话已运行并以空流 aborted 结束；之后重投同一 ID 才出现 500。直接原因最可信的是在线执行受请求取消影响，适配器把取消表现成 EOF；重投撞上已存在的消息 ID 是独立问题。无需假设 seq 冲突。现在的 admission 已异步接收、检查 ID，应先锁定已正确行为，只修测试暴露的缺口。自动窗口另有独立证据：该模型未报告窗口，成员手动覆盖 32768；当前自动逻辑可能给 0 而执行层有兜底。

## Task 1: 锁定一次接收、一次执行

边界：`api/contractimpl/admission.go`、运行控制与 `prompt_admission_test.go`。延迟 provider 用信号阻塞/释放，不靠 sleep。验证回执先于完成、请求取消不终止已接收工作、显式停止终止；同 ID 同内容的执行中/完成后/并发重投只落一条用户消息、触发一次执行；异内容冲突。已绿则保留现实现。验证：`go test ./api/contractimpl -run 'Admission|PromptRetry|PromptDisconnect' -count=1`，核对新增用例确被运行。无依赖。

## Task 2: 区分取消、provider 错误与空流

边界：`internal/piagentcoddy/provider.go`、`internal/piagent/loop.go` 和相邻测试。用首事件前取消、带部分响应取消、正常 EOF、上游错误四类流检验返回原因；不把截断的工具调用执行或记为成功。验证：`go test ./internal/piagent ./internal/piagentcoddy -count=1`。依赖 1。

## Task 3: 统一有效窗口

边界：`api/contractimpl/{team,model_config,compaction,provider,turn_team}.go`、模型窗口契约与梯队表单。测试覆盖显式席位值、模型设置、provider、目录、未知兜底，以及扣除开销后真正为零，验证清空覆盖值与预览一致。保留来源用于标识估算。验证：`go test ./api/contractimpl -run 'Team|Window|Compaction' -count=1`；浏览器选择模型、清空并保存、重开比对。无依赖。

## Task 4: 为执行成员配置单次派工时限

边界：`internal/agentconfig/teams.go`、`api/contract/ops_team.go`、`api/contractimpl/{team,team_catalog,subagent}.go`、`ui/packages/app/src/settings/teams/` 及 en/zh。允许 staff 每席位配置可选的非负秒数，缺省/0 表示没有额外派工时限；建议上限 86400 秒，前后端一致，拒绝负数和非整数。限时上下文从父任务派生，只包一次所选成员的执行，正常结束释放 timer。明确报告成员到期、主动停止或供应商失败；不重派、不终止负责人，不承诺撤销已经发生的副作用。测试配置新增/读取/清除、无字段旧配置、超时阻塞的 provider/可取消工具、父任务仍可执行、父取消向下传播。验证：`go test ./internal/agentconfig ./api/contractimpl -run 'Team|Member|Delegat' -count=1`；`cd ui && pnpm generate` 后检查 settings 表单与 TS 类型。依赖 2、3。

## Task 5: 单一来源的中文 PineCode 运行时指令

边界：`internal/prompts`、`internal/agent/{prompt,compact}.go`、`api/contractimpl/{prompt,subagent}.go`、内置技能。按调用点建清单，区分活跃模板、遗留未接线模板、按需技能、运行时片段及用户文件。先用普通/负责人/成员/首次与增量压缩的最终请求样本锁定能力和协议，再重写。实际注册的工具名、参数、权限和五字段报告不翻译或虚构。保留项目指令、许可证和用户自建技能原文。验证：`go test ./internal/prompts ./internal/agent ./internal/skills ./api/contractimpl -count=1`。与 4 顺序集成，避免同时修改成员装配。

## Task 6: 首条有效消息触发标题模型

边界：`api/contractimpl` 的首条消息处理、标题配置和会话更新；复用 Task 5 的模板解析。测试 provider 分离对话与无工具标题请求，核对 provider/model/variant 与计数。成功后有条件写入并发出改名事件；人工改名优先。复用到手动重新生成，失败保留原值。验收包含重复投递、子会话、原有标题、空返回、取消/超时、重载。验证：`go test ./api/contractimpl -run 'SessionTitle|PromptRetry' -count=1`。依赖 1、5。

## Task 7: 提示词设置及其生效边界

边界：Go 配置与契约、Task 5/6 的解析入口、设置页导航/编辑状态、`en.ts`/`zh.ts`。后端管理可编辑键、默认值、持久化覆盖及模板校验；不开放任意文件路径。写入不合法时保留旧值。页面显示内置/自定义，支持保存、恢复、切换未保存草稿提示。不将角色权限或动态工具列表交给文本覆盖控制。测试配置重载、错误覆盖、恢复默认以及下一次模型请求的真实文本；前端验证草稿、失败与恢复状态。验证：`go test ./api/contractimpl ./internal/prompts -run 'Prompt|Template' -count=1`、`cd ui && pnpm generate`、`cd ui/packages/app && pnpm exec tsc --noEmit` 和真实浏览器。依赖 5、6。

## Task 8: 分支独立服务端到端验收

使用临时数据库和唯一路径/端口，不替换现场 `:4007`。`go test ./...`、`go build .`（输出到临时目录）、`cd ui/packages/app && pnpm build`；执行可用的前端单测，若 Bun 不可用则如实记录，不用类型检查冒充测试通过。浏览器验证标题事件、设置的保存/恢复、窗口来源、成员到期；采集 SSE 和时间线逐帧增长。最后用原两种模型在新测试会话复核一次正常派工，核对文件而非仅 HTTP 状态。停止测试服务，记录实际命令与结果。依赖以上各项。

## Review Focus

优先审查：重复派工或重复标题费用；取消后继续执行写工具；超时抢占了主动取消/上游错误；标题结果覆盖新的人工作名；配置被跨服务实例混用；模板覆盖扩大权限、泄露上下文或显示未实现功能。未报告窗口的估算和非常小的真实窗口必须可区分；用户内容和凭据不能进入诊断报告。