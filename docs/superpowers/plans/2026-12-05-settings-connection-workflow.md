# 提供商、模型与干部梯队设置实施计划

设计：`docs/superpowers/specs/2026-12-05-settings-connection-workflow-design.md`。在 `feat/settings-connection-workflow` 从 `53d10cb` 独立实施，每项先跑新增验收的 RED，再用 SDD 记录 GREEN。命令从工作树根目录运行；Go 使用 `/usr/local/go/bin`，前端使用 `zsh -lic` 的 Node 24。不要连接或重启现有开发实例；浏览器用隔离端口、临时数据库和本地上游替身。

## Task 1: 无写入的提供商草稿探测

- **行为**：`provider.probe` 返回候选或可识别失败；可用当前保存记录补未提供的密钥（不从其他提供商取用，不在响应和诊断暴露密钥）。已有 `provider.models` 刷新行为保持不变。
- **归属**：`api/contract/ops_provider.go`、`api/contractimpl/{boot,provider}.go`、`service/provider/provider.go`；复用 adapter 模型发现函数，不调用 Create、Update 或 RefreshModels。通过 `pnpm generate` 同步 OpenAPI、heyapi 和 adapter。
- **验收**：在 `api/contractimpl` 加 `TestProviderProbe`，用 `httptest` 上游走真实契约，覆盖新增成功、上游失败、编辑借用已有密钥、编辑探测后原配置与选中模型均不变。缺失记录返回 404。用同一个本地替身断言只调用模型发现，不发推理请求。
- **验证**：`zsh -lic 'export PATH=/usr/local/go/bin:$PATH; go test ./api/contract ./api/contractimpl ./service/provider'`；`zsh -lic 'export PATH=/usr/local/go/bin:$PATH; cd ui && pnpm generate'`。无依赖。

## Task 2: 提供商表单分离探测与保存

- **行为**：可见的「测试连接并获取模型」只调用探测，刷新候选不吃掉已选模型，草稿变更或关闭后丢弃旧请求结果；显式保存才 create/update。高级字段默认收起。提供商列表提供直达对应模型分组的入口；自定义移除具名确认。
- **归属**：`settings/providers/add-dialog.tsx` 和 `providers.tsx`，现有 `shell.tsx` → `models.tsx` 定位链与两种语言词条。
- **验收**：加提供商探测状态转换用例（探测结果属于旧草稿/关闭后不能成为可用候选，失败可重试）；浏览器网络断言「探测→取消」无创建/更新，保存后点模型入口定位分组，取消移除无删除请求。
- **验证**：`zsh -lic 'cd ui && pnpm build'`，配合任务末尾的隔离 Chromium 工作流。依赖任务 1。

## Task 3: 模型目录优先，明确开关和批量范围

- **行为**：搜索和目录位于会话标题生成模型前；开关可见文案说明作用于模型选择器；参数入口独立。批量菜单按实际整组范围计数并命名，不随搜索结果偷换含义。保持 Console/免费分组与跨页定位。
- **归属**：`settings/models/models.tsx`、`providers/models/provider-group.tsx`、设置 CSS 和 en/zh 词条。
- **验收**：增加模型整组目标用例，两个提供商及免费/非免费同时存在、一个搜索命中，验证整组数量与受影响条目吻合且不改其他组；浏览器检查中文标题和批量作用说明。
- **验证**：`zsh -lic 'cd ui && pnpm build'`，配合任务末尾的隔离 Chromium 工作流。与任务 2 共享模型页定位，因此在其后验收。

## Task 4: 梯队可读、可重试、窄屏可编辑

- **行为**：区分读取中、请求失败、真实空态；编辑时可用名称、提供商、ID 搜索并区分同名模型；保存前显示角色、名称、上下文错误；删除确认。权限候选失败与为空不同，390px 单栏、无横向页面滚动。
- **归属**：`settings/teams/{teams,team-dialog}.tsx`、其生命周期状态、设置 CSS 与 en/zh 词条。
- **验收**：梯队列表状态转换测试覆盖加载、失败、重试及返回结果；浏览器 mock 首次 GET team 失败后重试，确认空态不是失败；同名模型可辨，非法值指出字段，取消删除不发送请求，390px 验证权限编辑和提交入口。
- **验证**：`zsh -lic 'cd ui && pnpm build'`，配合任务末尾的隔离 Chromium 工作流。无业务依赖。

## 集成回归

1. 运行 `zsh -lic 'export PATH=/usr/local/go/bin:$PATH; go test ./...'`；分开报告基线和变更引入的失败。
2. 运行 `zsh -lic 'cd ui && pnpm typecheck && pnpm build'`；如类型检查有基线失败，单独跑构建并比较诊断，不能把流水线短路算作构建通过。运行 app 前端单元测试；若 Bun 不可用，选用现有 Node 24 支持的纯逻辑测试或隔离 Chromium 验收，不伪造 Bun 结果。
3. 隔离端口运行新后端和 web，使用本地上游模型列表与临时数据库；用 Chromium 核对 1280px 与 390px 的三页流程和弹窗、跨页焦点、异常和请求计数。清理这次会话启动的进程。

## Review Focus

1. 探测凭据是否被回显；编辑草稿改变上游目标时，是否可能把已存凭据发给意外目标。保持现有出站安全约束，不降低验证。
2. 导航、编辑、探测、保存重叠时，迟到结果是否影响另一个草稿或服务器。失败和取消必须保留已保存状态。
3. 批量可见性的实际集合与数值是否始终一致；分组键和模型引用是否兼容。
4. 梯队选择器长名称、焦点返回、窄屏权限、数据加载失败；保存契约与权限语义不变。

## 验收结果

- Go：`go test ./...` 通过。扩充候选上下文窗口断言后，`go test ./api/contract ./api/contractimpl ./service/provider` 再次通过。探测契约验证了成功和失败均不写入、编辑保留原记录、切换地址不复用原凭据、上游错误正文不外传。
- Web：`pnpm generate`、`pnpm build` 通过。独立 worktree 构建使用了主工作树已有的 Git 忽略静态资源，不改跟踪文件。`pnpm typecheck` 未通过；与同一 HEAD 的隔离基线相比，归一化后的 100 条不同诊断完全一致，无新增。Bun 不可用，未运行 Bun 全量前端套件；用 Node 24 跑三项新增回归，3/3 通过。已有测试文件未修改。
- 隔离 Chromium：桌面端验证添加提供商时探测不持久化、取消不发创建请求、显式保存并跳转到模型目录；模型页用真实键盘打开批量菜单、指针隐藏目标组且另一组不变，独立参数弹窗可打开。390px 验证编辑提供商测试并取消后数据库不变、模型页面无横向溢出；一次梯队 GET 500 后重试到正确空态，单栏弹窗宽度 358px 且 `scrollWidth == clientWidth`，可选择带提供商标识的模型、展开权限并保存；取消具名删除未发送 DELETE。未验证真实远端提供商、全量键盘遍历或英文界面。
- 四项聚焦回归已记入 SDD ledger。独立审查代理未运行；代码在当前 worktree 中，未合并或推送。
- 最终复验：新临时数据库中，探测后取消发送 0 次创建请求，数据库保持为空；选中候选后显式保存发送 1 次创建请求，并保留候选的 90,000 上下文窗口。点击「查看模型」后进入 `/settings?tab=models`，焦点落在刚保存的提供商分组，且分组内显示已选模型。重新运行 `go test ./...` 退出 0；`pnpm typecheck` 与隔离基线比较为 100 → 100（新增 0、移除 0）。
