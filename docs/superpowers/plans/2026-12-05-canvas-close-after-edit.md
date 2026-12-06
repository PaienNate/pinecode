# Canvas 在资源变化后关闭

编辑页面资源、尚未完成下一次轮询时关闭，关闭报告先被版本检查拒绝为 409，租约没撤销。关闭只能撤销有效令牌所指的所属会话租约，不需要资源还是同一版本；非关闭诊断继续要求当前版本。

## Task 1: 资源更新后关闭仍立即撤销

在 `TestCanvasFrames` 中复现资源更新后先拒绝过期诊断，再允许所属会话关闭旧帧；检查跨会话拒绝、资源 URL 404，及 `canvas_inspect` 无报告。用真实 Chromium 重跑编辑后关闭及独立文件页双文件刷新下载。

验证：`go test ./internal/canvas ./api/contractimpl -run 'TestCanvas'`，再跑 `go test ./...` 与隔离浏览器验收。
