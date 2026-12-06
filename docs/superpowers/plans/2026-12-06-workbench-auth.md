# 工作台账号与本地测试模式

依据：`docs/superpowers/specs/2026-12-06-workbench-auth-design.md` 与已批准的 Web 后端整合总方案。

## Task 1: 默认门禁与回环测试模式

工作台业务与 SSE、资源请求统一进入门禁；无凭证拒绝。默认禁注册。显式本地测试模式不放行独立账号/后台层。测试：`go test ./api ./api/h ./utils .`。

## Task 2: 浏览器会话与首位管理员

通过现有用户服务实现同源登录和退出、Cookie 防跨站写、首位管理员本机初始化。覆盖撤销与过期流关闭。测试：`go test ./api/... ./service/user .`。

## Task 3: Solid 登录与管理设置

未登录不启动工作台数据和 SSE；同登录态进入管理员后台。测试：`cd ui && pnpm test && pnpm build`，另用浏览器验证登录、管理、退出。

## Review Focus

公开路由必须精确；`--no-auth` 的监听边界与反代边界都要核对；已有账号接口兼容不得被工作台门禁误拦截。资源和 SSE 拥有独立注册路径，不能仅在 dispatcher 加鉴权。之后继续总方案的 11 项清理、19 项接线及余额/统计替换。