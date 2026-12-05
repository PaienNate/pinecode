# 会话目标的用量结算与总结终态

## Bug note

在 `9feefd8` 上，finishGoal 把用量和独立判定一起做版本条件写入。暂停应撤销旧判定，但不能撤销 provider 已经报告的工作用量。另一个问题：总结回合的失败先于总结终态处理；一次临时错误可能安排第二条总结合成消息。

## Task 1: 持久化已发生的用量

受控 worker 实际返回用量，阻塞 judge 后用命令暂停再恢复。检查 SQLite 中的累计值、剩余预算和迟到判定。保存用量不应恢复、替换或创建 goal。验证：`go test ./api/contractimpl ./internal/goal -run 'TestGoalUsage|TestGoalRaces|TestGoalSupervisedTurns|TestGoalStore'`。

## Task 2: 总结无论成功失败均终止

让耗尽预算的目标执行总结、以可重试的 provider 错误收尾，再运行调度入口。断言总结只被投递一次，失败原因可见，重试计数不增加。验证：`go test ./api/contractimpl ./internal/goal -run 'TestGoalWrapup|TestGoalGuards|TestGoalFailurePolicy'`。最后执行完整 Go 构建、测试和相关竞态检查。
