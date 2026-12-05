# /goal 预算选项的存在性

## Bug note

`b98f4ce`：配置非零 `goal.token_budget`，再设置正文含 `--tokens` 的目标，预期继承配置，实际可能得到不限额的 0。首要原因是 handler 搜索整段字符串，忽略解析器区分的选项边界。另需确认 YAML 默认预算确实读入，否则即便正确判断缺省也无法继承预算。

## Task 1: 按解析结果继承工作预算

用 `TestGoalCommandPersistsTokenBudget` 从临时 YAML、session.command 到 SQLite 快照覆盖正文含标志、显式零、显式正数。只有前导预算选项可覆盖配置；正文不变。不改线上契约。验证：`go test ./internal/goal ./api/contractimpl -run 'TestGoalCommandPersistsTokenBudget|TestParseGoalCommand|TestGoalGuards'`，并运行全量 Go 测试和构建。
