# Canvas 帧地址续期

原帧 URL 的签名在五分钟后失效；轮询换了上报令牌，却没有更新帧地址，按需资源返回 404。保留同一个地址并由已打开的画板续期，不重载页面状态。版本变化、停止续期和关闭仍应撤销或到期。

## Task 1: 保持正在打开的 Canvas 帧地址有效

添加时钟驱动的 `TestCanvasLeaseRenewal` 及 HTTP 回归；对同一帧和版本续期。浏览器验证初始 TTL 之后按需读取和上报、刷新个人文件页后下载、重开已有含节点和连线的画板、关闭后诊断清理。

验证：`go test ./internal/canvas ./api/contractimpl -run 'TestCanvas'`，重新生成 SDK、构建前端并运行隔离 Chromium 验收。
