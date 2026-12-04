# OpenCode Web UI — standalone

OpenCode 的 Web 前端（`packages/app` 及其依赖闭包）从
[anomalyco/opencode](https://github.com/anomalyco/opencode) 抽取成的一个**独立前端项目**。

它只做一件事：**把 OpenCode 的界面跑起来，连你自己的后端。**

- 不含任何后端代码（`@opencode/core` / `server` / `sdk` / `ai` 都不在构建里）
- 前端通过 HTTP + SSE 与后端通信，契约见仓库根目录的 `openapi.json`
- 已裁剪：i18n 只留 **en / zh**；移除 **voice（语音通话）**、**automations（定时自动化）**、**lab（组件工坊）**
- 保留：**usage 用量看板**

---

## 技术栈

| 项 | 版本 |
|---|---|
| Solid.js（细粒度响应式，无 VDOM） | 1.9.17 |
| Vite | 8.2.4 |
| TailwindCSS | 4.3.3 |
| TypeScript | 6.0.2 |
| Node.js | **≥ 20**（实测 v24.14.0） |
| pnpm | 10.27.0 |
| 渲染 | 纯客户端，无 SSR |

---

## 快速开始

**不需要 bun。** 只需要 Node ≥ 20（rolldown 用到 `node:util.styleText`，Node 18 会崩）。

```bash
# 1. 安装依赖
pnpm install

# 2. 开发模式（默认连 http://localhost:4096）
pnpm dev

# 3. 生产构建 → packages/app/dist
pnpm build
```

> **Node 版本必须 ≥ 20。** 本机默认是 node 18，需要先切到 24：
> ```bash
> export PATH="$HOME/.nvm/versions/node/v24.14.0/bin:$PATH"
> ```
> 或者用 `nvm use 24`。
>
> 如果坚持用 bun：`bun install` + `bun --bun run build` 同样可行
> （bun 1.4.4 实测通过）。但 pnpm 路径已验证，二者产物一致。

---

## 接到你自己的后端

### 方式一：同源部署（推荐）

生产构建里，前端的后端地址是 `location.origin`（**构建期固定**，见
`packages/app/src/runtime/platform/web.ts`）。所以：

```
你的 Go 后端
├── /                    → serve packages/app/dist 静态文件（SPA 回退 index.html）
├── /api/*               → 你的 API（契约见 openapi.json）
└── /api/event           → SSE 事件流
```

把 `packages/app/dist` 整个目录丢给你的后端即可，**前端无需任何改动**，也不用配 CORS。

### 方式二：构建期指定其他地址

```bash
cd packages/app
VITE_OPENCODE_SERVER_HOST=127.0.0.1 VITE_OPENCODE_SERVER_PORT=8080 bun --bun run build
```

### 方式三：运行时手动填地址

以 `VITE_OPENCODE_SERVER_MODE=none` 构建，前端启动后不进任何后端，
在设置里手动添加服务器 URL（注册表支持多后端切换、持久化）。

---

## 后端必须满足的契约

完整接口定义见 **`openapi.json`**（**108 个操作 / 37 个事件 / 333 个 schema**）。
这些是 UI 真正调用的全部接口；`client.ts` 里另有 73 个 UI 从不请求的接口，已从文档移除。

### 认证

HTTP Basic，**用户名固定是 `opencode`**，密码任意：

```
Authorization: Basic base64("opencode:" + password)
```

不设密码则该头可省略。注意 `openapi.json` 的 `securitySchemes` 是空的——这个约定只能从
源码 `packages/app/src/runtime/server/api.ts` 读到。

### 启动必需（缺一个就白屏/连不上）

| 接口 | 用途 |
|---|---|
| `GET /api/info` | 版本 + 主机名，健康检查 |
| `GET /api/location` | 当前目录 |
| `GET /api/project` | 项目列表 |
| `GET /api/event` | SSE 事件流 |

### SSE 两条硬规矩

1. **第一条事件必须是 `server.connected`**，否则客户端判定连接失败
   （`packages/client/src/solid/connection.ts`）。
2. 必须有**心跳**（注释行也算字节）。空闲超时内收不到任何字节会被 watchdog 断开重连。

### 前端不会用到的（可以完全不实现）

`pty.*`（终端走的是 `experimental.persistentPty.*`）、`plugin.*` 的大部分、
`mcp.*` 的大部分、`integration.*`、`agent.*` 的写操作等。
未实现的接口会让对应面板空着，**不会让 UI 崩溃**。

---

## 目录结构

```
packages/
├── app/            前端主体（Solid.js，15.1 万行，957 个源文件）
├── ui/             设计系统（80 个组件）
├── session-ui/     会话时间线 / 消息渲染 / markdown / diff
├── client/         HTTP 客户端（从 protocol 生成）
├── schema/         共享类型（Effect Schema）
├── protocol/       API 契约源头 + 上游完整 openapi.json（参考用）
├── gui-plugins/    前端插件渲染器（终端 / 文件 / Office 预览等）
├── plugin/         插件运行时（只用到 /gui/* 子路径）
├── plugin-browser/
├── patchmark/      markdown 流式解析
├── util/
├── theme/          仅为满足依赖解析（type-only）
├── ai/             仅为满足依赖解析（type-only，test 目录已删）
├── httpapi-codegen/ 仅 dev（重新生成 client 用）
├── http-recorder/   仅 dev
└── desktop/        只有 4 个图标文件（构建期 vite.icons 需要）
openapi.json        裁剪后的 API 契约 ← 交给后端团队的就是这个
```

---

## 产物规模

| 阶段 | 非 sourcemap | 含 sourcemap |
|---|---|---|
| 原始 | 96 MB | 176 MB |
| 仅裁 i18n | 89 MB | 158 MB |
| 再裁 voice/automations/lab | **81 MB** | 143 MB |

2783 个文件。体积大头是 shiki 语法高亮（每个语言一个 chunk）、`ghostty-web` 终端、
Office 预览的 wasm，以及字体。这些都能继续裁，见 `PRUNING.md`。

---

## 已验证

### 构建（无 bun）

- **`pnpm install`** → 967 个包，32.5 秒
- **`pnpm build`（node v24.14.0）** → 退出码 0，29.5 秒，2783 个文件
- `bun install` + `bun --bun run build`（bun 1.4.4）→ 同样成功，产物一致
- `openapi.json` → JSON 合法，**0 个悬空 `$ref`**，15 个关键接口齐全

### 端到端（真浏览器 + 真后端）

后端实测为 **opencode v2.0.27**（前端抽取自 v2.4.4，跨 4 个 minor 版本）。
用 chromium（Playwright）加载 `dist`，API 经代理注入 Basic 认证：

| 检查项 | 结果 |
|---|---|
| 页面标题 | `OpenCode` |
| `#root` 子节点 | 2（已挂载） |
| DOM 长度 | 272,923 字节 |
| **console 错误** | **0** |
| **未捕获异常** | **0** |
| **请求失败** | **0** |
| API 调用 | 11 个，全部 200 |

实际打通的接口：

```
/api/info      /api/location   /api/project    /api/session
/api/vcs       /api/provider   /api/model      /api/integration
/api/session/active            /api/session/{id} ×2
```

SSE 首帧正确（客户端的硬性要求）：

```
data: {"type":"server.connected","data":{}}

: heartbeat
```

页面渲染出真实数据：项目列表、会话历史、成本统计均正常显示。
**协议、事件名、认证方式与 `openapi.json` 完全吻合。**

### 验证脚本

```bash
# 托管 dist + 代理到真后端（自动注入 Basic 认证），然后浏览器打开
node scripts/verify-serve.mjs "$PWD/packages/app/dist" http://<host>:4096 opencode '<password>' 3001

# 自动化检查：console 错误 / 未捕获异常 / 失败请求 / API 状态 / 截图
node scripts/verify-browser.mjs http://127.0.0.1:3001 /tmp/ui.png
```

## 未验证

- `typecheck`：未跑（会暴露 type-only 依赖缺口）
- 单元测试：未跑（部分测试仍引用已删除的语言/特性）
- 写操作链路：只验证了只读接口；`session.prompt` 等写接口未实测
- 部分面板：`plugin.*`、`mcp.*` 等未实现的后端接口，对应面板未逐一点开
