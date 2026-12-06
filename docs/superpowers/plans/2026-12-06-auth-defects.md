# 登录与配置缺陷（2026-12-06）

## 缺陷说明

同一份报告里的四个独立缺陷。排在最前的是调查结论，其后每个缺陷一个任务。

### 现场证据

- `--no-auth` 实例（`/tmp/pinecode-3000`，`noAuth: true`）：
  `curl -s :3000/api/websearch/settings` → `401 {"code":"MISSING_TOKEN","message":"无权限"}`，
  而同实例 `/api/v1/ui/config` 回 `{"noAuth":true,...}`。工作台门禁已放行，专门设置页仍要管理员令牌。
- `:4007`（要求登录）日志：`11:34:41` 登录成功，`/api/info` 探活 `200`；`12:14:48` 出现一条
  `401 GET /api/info`，此后无请求。数据库里该会话令牌仍然存在且未过期（`expired_at` 12-21），
  说明是浏览器不再发送 Cookie，而不是服务端撤销。
- 失败回合的错误原文：`system message must have content … "param":"messages.1.content"`。

### 已定位的三条机制

1. **本地测试模式配置搜索引擎提示无权限**：`api.Init` 无条件调用
   `h.ProtectWebSearch(api, config.AdminTokens)`；`ProtectWebSearch` 与 `noAuth` 无关，
   对 `websearch.settings.*`/`websearch.test` 一律套 `AdminOrUserTokenMiddleware`。
   `--no-auth` 下没有登录、没有管理员身份，令牌无从获得，设置页永远 401。
2. **登录一会儿突然登出**：`browserSessionResponse` 签发的 Cookie 没有 `MaxAge`/`Expires`，
   是浏览器会话 Cookie，浏览器关闭或换回会话即丢弃；而服务端令牌是 15 天。
   浏览器一侧的有效期短于服务端授予的有效期，于是「登录一会儿突然就登出」。
3. **`system message must have content`**：`piagent.declareToolChanges` 用
   `SystemMessage{Content: ""}` 声明工具变更（`internal/piagent/loop.go`），
   `piagentcoddy.ToLLMMessages` 把每条 SystemMessage 原样转成 `llm.Message{Role: system}`，
   OpenAI 形状的请求就发出 `{"role":"system","content":""}`。工具声明插在首条 system 之后，
   正好是 `messages.1`。供应商拒绝空正文的 system 消息。

### 待定位

4. **改完提供商模型要刷新页面才生效**：契约层 `model.list` 每次从库里读 `KeptModels`，
   服务端不缓存，怀疑点落在前端失效/同步的键（`data.location.provider|model` 按
   `locationKey` 分桶，设置页用 `props.directory` 或 `defaultLocation()`，会话页用
   `session.location.directory`，两者可能不是同一个桶）。

## Task 1: 本地测试模式下放行搜索引擎设置

`ProtectWebSearch` 接受 `noAuth`，与 `ProtectWorkbench` 同样在本地测试模式下不要求管理员令牌。
账号/管理接口（`/api/v1/admin/*`）不受影响。
测试：`go test ./api/h ./api`（新增：`noAuth` 为真时 `websearch.settings.get` 不再 401）。

## Task 2: 浏览器会话 Cookie 活到令牌过期

`browserSessionResponse` 给非空令牌的 Cookie 写 `MaxAge`/`Expires`，与服务端 15 天令牌一致。
测试：`go test ./api`（新增：登录响应 Cookie 带 `MaxAge > 0`，登出仍是 `MaxAge: -1`）。

## Task 3: 不向供应商发送空 system 消息

`piagentcoddy.ToLLMMessages` 跳过正文为空的 SystemMessage（工具声明只服务于 pi 的转写，不在线协议里）。
测试：`go test ./internal/piagentcoddy`（新增：空正文 system 消息不进入 `llm.Message`）。

## Task 4: 提供商模型改动无需刷新页面

定位前端失效键与服务端读取路径后修复。
测试：对应包的单元测试（`zsh -lic 'cd ui && pnpm test'`）。

## Review Focus

- `--no-auth` 的边界只放开工作台设置，不放账号与管理接口。
- Cookie 有效期改动不得削弱退出（`MaxAge: -1` 仍生效）与同源写校验。
- 空的 system 消息若是唯一一条 system 消息，仍必须不发送；不得为了绕过工具声明而删掉真实系统提示。
