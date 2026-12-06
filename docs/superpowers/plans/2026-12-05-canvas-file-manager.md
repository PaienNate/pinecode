# Canvas 与独立文件管理器实施计划

设计：`docs/superpowers/specs/2026-12-05-canvas-file-manager-design.md`。在 `feat/canvas-file-manager` 中实现；不重启或改动现有常驻服务。每项先添加失败测试，独立验证并登记 SDD，再进入下一项。

## Task 1: 工作区上传 API

- 在 `api/contract` 和 `api/contractimpl` 增加适合文件管理器的二进制上传操作，复用工作区根检查，在现有目录持久保存，不影响会话附件写入。限制体积；上传取消或失败清理临时内容；同名冲突用底层原子不覆盖操作处理。
- 在 `files_wire_test.go` 验证指定子目录落盘、二进制一致、连续及并发的同名冲突、超限/中断不留可见文件。
- 验证：`go test ./api/contract ./api/contractimpl -run 'Test.*WorkspaceUpload'`。

## Task 2: 独立个人目录 API

- 在 `api/contract`、`api/contractimpl` 和必要的服务入口接入个人目录的列目录、下载、创建子目录、上传；根只从服务配置得出，配置或操作者授权不齐时关闭。复用 Task 1 的持久上传，不把个人根交给 session、公共文件 API 或代理；对重叠根目录做显式隔离。
- HTTP 集成覆盖未配置/无凭据、授权后操作、根外路径或链接、普通 workspace API 不能访问个人根、同名不覆盖。读文件用安全下载响应。
- 验证：`go test ./api/contract ./api/contractimpl -run 'Test.*PersonalFiles'`。

## Task 3: 两处上传入口与个人文件页

- `ui/packages/app` 主导航加独立「文件」路由，不读会话或项目上下文；`ui/packages/gui-plugins/src/file` 为会话目录增加「上传」，通过宿主暴露工作区上传能力。复用上传进度传输，不使用附件临时目的地。个人页提供目录导航、创建目录、下载，两个入口共享上传状态逻辑，文案中英同时落地。
- 测试上传状态：选中目录快照、多个文件的进度和错误、取消及切换目录时不误刷；浏览器验收从无会话进入文件页、创建目录、上传和下载，再在工作区侧栏上传。
- 验证：在 `zsh -lic` 下运行 `cd ui && pnpm generate`，再 `cd packages/app && pnpm build`；用隔离进程执行真实浏览器验收，保留日志。前端新测试使用项目 Bun runner；若环境不提供 Bun，记录并通过隔离的可用运行方式执行等价测试，不改写既有脚本。
- 依赖：Task 1、2。

## Task 4: JSON Canvas 和代理工具

- 在 Go Canvas 域与 `internal/tools` 接入 JSON Canvas 读写、`canvas_show` 和 `canvas_inspect` 参数及作用域。代理通过工具输出可定位画板/帧的引用；按页面与尺寸去重。跨会话/工作区子代理不得借用访问范围。
- 单测覆盖新文件、已有节点/边与未知属性保留、桌面/手机尺寸、重复打开、无报告、工作区不匹配；更新 `internal/agent` 工具权限的逐项契约测试，保留主代理不直接写文件的限制。
- 验证：`go test ./internal/... -run 'Test.*(Canvas|ToolFace|ToolSet)'`。

## Task 5: Canvas 帧资源与诊断

- 在 Go 契约/实现接入短期、与帧和版本绑定的预览能力与诊断上报；同一个页面资源根可加载相对资源，帧不共享应用身份，同时不能触及独立文件管理器。浏览器报告有大小、寿命和数量限制。
- HTTP 测试覆盖合法相对资源、版本更新、会话不匹配、根边界和敏感路径、无报告、忽略旧报告与报告上限。
- 验证：`go test ./api/contract ./api/contractimpl -run 'Test.*Canvas'`。
- 依赖：Task 4。

## Task 6: Canvas 文件查看器与浏览器集成

- 在内置文件插件接 `.canvas` 预览和查看源码、从 HTML 文件打开画板、工具输出导航；支持桌面/手机帧、平移缩放、资源变更刷新、诊断桥接；文本/链接/组/连线可见。普通非 Canvas 文件保持原行为。
- 浏览器验收：打开含相对 CSS 和 JS 的两个尺寸帧，脚本交互与错误上报，修改资源后新报告生效；关闭时 `canvas_inspect` 明确无报告；已有 JSON Canvas 的非 HTML 节点和连线显示。
- 验证：在 `zsh -lic` 下执行 `cd ui && pnpm generate && cd packages/app && pnpm build`；用隔离 Chromium 执行上述场景。
- 依赖：Task 4、5。

## Task 7: 文档与回归

- 给部署文档补启用方式、授权、目录选择/隔离及上传限制；用户文档补独立文件页和 Canvas 工具示例。验证生成产物、Go 格式和 `git diff --check`；运行 `go test ./...`、受影响前端测试、前端构建和类型检查，区分上游基线与新错误。
- 依赖：所有任务。

## Review Focus

1. 现有工作区读、附件与 agent 文件工具是否能间接访问个人目录；授权和范围必须由服务端决定而非页面导航。
2. 上传的取消及竞争条件，包含临时文件可见性、剩余容量和跨符号链接目录。
3. 沙箱网页的同源限制、路径解析、凭据隔离；页面日志是数据而不是指令；后发报告不能冒充当前帧。
4. 无会话路由启动、慢请求切换目录、键盘可操作性及移动端布局；不引入已有会话文件浏览的回归。
