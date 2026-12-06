# AGENTS.md

给后来者的现场笔记。这里写的都是踩过的坑和验证过的做法，不是理想设计。

## 这个项目是什么

PineCode：Go 后端 + Solid 前端的 Web 编码代理。**只保留 Web 面** —— 桌面壳、TUI、浏览器插件、主题包都已删除，不要再往回加。

- 后端：Go，`api/contract` 是接口契约的唯一权威
- 前端：`ui/packages/*`，pnpm workspace，Solid + Vite
- 10 个包：`app client gui-plugins patchmark plugin protocol schema session-ui ui util`

## 环境：必须用 zsh

**这是最容易浪费半小时的坑。**

```bash
bash -c 'node -v'   # v18 —— 跑 pnpm/vite 会炸
zsh -lic 'node -v'  # v24.14.0 —— 正确
```

bash 下 node 是 v18，`rolldown` 需要 `node:util styleText`，会直接失败。所有构建、安装、类型检查一律：

```bash
zsh -lic 'cd ui/packages/app && pnpm build'
```

使用 Node 24 和 pnpm 10.27.0；Web 工作区不需要安装 Bun。前端全量测试：`zsh -lic 'cd ui && pnpm test'`。

## 跑起来

后端（改了 Go 必须重启）：

```bash
cd /home/pinenut/GolandProjects/pinecode
make backend          # → bin/pinecode（未编前端时只带占位，UI 由 make ui 生成）
# 改了前端要一起发：make build = ui → embed → backend
# 找到旧 pid 再 kill，不要用 pkill -f 匹配自己（见下）
PID=$(ss -ltnp | grep ':4007' | grep -oE 'pid=[0-9]+' | cut -d= -f2); kill $PID
cd /tmp/pinecode-run && setsid nohup /home/pinenut/GolandProjects/pinecode/bin/pinecode >> server.log 2>&1 < /dev/null &
```

`make` 的目标：`ui`（pnpm 构建 dist）、`embed`（dist → `ui/dist`，`UI_EMBED_DIR` 可改道）、
`backend`、`build`（三步串联）、`clean`。二进制通过 `//go:embed all:dist all:pages` 自带 UI，
所以部署只需要一个可执行文件；`uiOverwrite` 仍可在运行时指向别的目录覆盖它。

版本只有一个来源：`github.com/earthboundkid/versioninfo/v2` 读 Go 写进二进制的 build info。
`/api/info.version`、关于页（服务端注入的 `<meta name="pinecode-version">`）、LLM/MCP/ACP 的
`User-Agent` 全部由 `internal/version` 的 `Short()` / `Token()` 派生，**没有 ldflags 注入**。

前端（**改了前端不用重启**，HMR 会推）：

```bash
zsh -lic 'cd ui/packages/app && \
VITE_OPENCODE_SERVER_HOST=172.21.4.31 VITE_OPENCODE_SERVER_PORT=3000 \
PINECODE_BACKEND=http://127.0.0.1:4007 \
setsid nohup ./node_modules/.bin/vite >> /tmp/vite-dev.log 2>&1 &'
```

- 前端 `:3000`，通过 Vite 代理转发 `/api` 到后端 `:4007`
- 后端日志在 `/tmp/pinecode-run/server.log`，每个请求一行状态码与耗时

## 契约链路：不要加中间商

```
api/contract/*.go        ← 权威，手写
   ↓ go run . --dump-openapi
ui/openapi.huma.json
   ↓ heyapi
ui/packages/client/src/heyapi/{types.gen.ts,sdk.gen.ts}
   ↓ go run . --gen-adapter
ui/packages/client/src/heyapi-adapter/routes.gen.ts
```

一条命令跑完三步：

```bash
zsh -lic 'cd ui && pnpm generate'
```

**不要**恢复 `cmd/gencontract` 那套「UI 的 openapi.json → 生成 Go DTO」的反向生成器，已删除且不再维护。

## 调试方法论（这套把定位时间从小时降到分钟）

### 1. 先拿真实数据，不要猜

```bash
curl -s http://127.0.0.1:4007/api/session | head -c 400
curl -s -X POST http://127.0.0.1:4007/api/session/<sid>/prompt \
  -H 'content-type: application/json' -d '{"text":"hi"}'
```

看真实响应的**形状**，再和代码期望的形状逐字段对。本项目绝大多数 bug 是「服务端给 A，客户端读 B」。

### 2. 抓 SSE 事件流

前端的时间线完全由事件流驱动，不抓就看不见真相：

```bash
cd /tmp && rm -f sse.log
curl -N -s "http://127.0.0.1:4007/api/event" > sse.log 2>&1 & CPID=$!
sleep 2
curl -s -X POST "http://127.0.0.1:4007/api/session/<sid>/prompt" \
  -H 'content-type: application/json' -d '{"text":"测试"}'
sleep 12; kill $CPID
python3 -c "
import json,collections
c=collections.Counter()
for l in open('/tmp/sse.log'):
    if l.startswith('data:'):
        try: c[json.loads(l[5:])['type']]+=1
        except: pass
print(c.most_common())"
```

一次真实的流式回合应该看到这个顺序：

```
session.inbox.enqueued → inbox.delivered → execution.started
→ step.started → step.first-token → text.started → text.delta…
→ reasoning.* → tool.* → text.ended → step.streamed → step.ended
→ message.updated → execution.succeeded
```

缺任何一段，UI 就会「没反应」或「不实时」。

### 3. 用真浏览器验证（效率最高的一招）

`agent-browser` 不一定装了，但 Playwright 的 Chromium 通常在本机：

```bash
ls ~/.cache/ms-playwright/                     # chromium-1228/chrome-linux64/chrome
~/.cache/ms-playwright/chromium-1228/chrome-linux64/chrome \
  --headless=new --remote-debugging-port=9222 --remote-debugging-address=127.0.0.1 \
  --user-data-dir=/tmp/cdp-profile --no-sandbox --disable-gpu about:blank &
```

然后用 **node v24 内置的 `WebSocket`** 直接走 CDP，不需要装任何依赖：

```js
const targets = await (await fetch("http://127.0.0.1:9222/json/list")).json()
const page = targets.find((t) => t.type === "page")
const ws = new WebSocket(page.webSocketDebuggerUrl)
// 常用命令：Runtime.enable / Page.enable / Page.navigate
//          Runtime.evaluate  (returnByValue, awaitPromise)
//          Input.insertText / Input.dispatchKeyEvent
```

能拿到的东西：

- **toast 原文**：`[...document.querySelectorAll('[data-sonner-toast]')].map(n => n.innerText)`
- **未捕获异常**：监听 `Runtime.exceptionThrown`
- **逐帧采样**：每 120ms 读一次 `document.querySelector('[data-scrollable]').innerText`，能看到回复是不是**真的在增长**（流式验证的唯一硬证据）

两个必踩的坑：

- **不要用 `pkill -f "chrome-linux64/chrome"`**，它会匹配到你自己的 shell 命令行，把自己杀掉（表现为 `command failed: signal: terminated`）。用 `ss -ltnp` 找端口上的 pid，或者存 pid 变量再 kill。
- 页面默认停在首页，**必须先点进会话**才出现输入框：

```js
[...document.querySelectorAll('*')].filter(n => !n.children.length && n.textContent.trim() === '第一个对话')
```

输入框是 `contenteditable` 的 `DIV`，先 `focus()` 再 `Input.insertText`，最后 `Input.dispatchKeyEvent` 发 Enter。

### 4. 读错误原文，别数错误个数

`tsc` 的输出里那条被你跳过的 TS2739，往往就是用户在 toast 里看到的那句话。按**类别**收敛，不要只盯计数。

## 本项目已知的坑

### 契约与客户端

- **operationId 派生命名空间**：`SessionMessageList` → `session.message.list`。契约里没有顶层 `message`，写成 `api().message.list(...)` 运行时就是 `undefined`。
- **信封解包只看单值**：`{data: 非数组}` → `unwrap: true`，薄层返回 `ResponseBody["data"]`；`{data: 数组}`（列表/分页）→ `unwrap: false`，**必须保留信封**读 `.data` 和 `.cursor`。不要顺手把列表也解了。
- **数组可空性**：`api/h/huma.go` 里 `huma.DefaultArrayNullable = false`。删掉它，每个数组都会变成 `["array","null"]`。
- **判别器靠 Go tag**：字段要有 `enum:"user"` 这类标签，heyapi 才生成字面量类型，TS 才能窄化。
- **扁平入参**：UI 每个调用传一个扁平对象，`heyapi-adapter/call.ts` 的 `split()` 按路由表把它拆成 path/query/body。所以 `*Input` 别名必须同时包含 path 和 body：

```ts
export type SessionPromptInput = SessionPromptData["path"] & SessionPromptRequestBody
```

  只取 body 会得到一片 `Property 'sessionID' does not exist`。

### 服务端事件

- **每回合必须先发 `session.step.started`**，客户端靠它建 assistant 行。没有它，后面所有 `session.text.delta` 都会被 `editAssistant` 静默丢弃（行不存在）。
- **落库 id 必须复用流式那条 id**。用 `newMessageID()` 另造一个，刷新后同一回合会变成两行。
- **回合边界（idle 标记）必须持久化**。客户端 `SessionTurn.duration` 靠往回走遇到 `idle` 才停；历史里没有边界，耗时会一路退回到会话第一条消息（表现为 `311 分钟`）。
- **`time.firstToken` / `time.streamed` / `time.completed` 三件套**缺一不可：缺 `completed` 时长算不出，缺 `firstToken`/`streamed` 算不出 tok/s，缺 `tokens` 分子是 0。
- **delta 转发**：`internal/piagent/loop.go` 只在 `event.Partial != nil` 时转发更新，而 provider 只在 `start` 带 Partial。修法是把当前 partial 挂上去再转发，不要反过来改 provider。

### 前端

- **`session-ui` 的 `vite` devDependency 不能删**，`tsconfig` 里 `vite/client` 类型支撑 `?raw` 和 `import.meta.glob`。
- **不要删 `session-ui/src/lab/` 的 fixtures/scenarios**，那是活代码；只有 `index.ts` + `current-session-lab.tsx` 可能是孤儿。
- **Vite 是单入口普通 Solid 项目**：不要 PWA、不要自定义图标插件、不要多份配置文件叠加。
- **字体/颜色/滚动条**都有集中规则，见 `ui/packages/app/AGENTS.md`（那份是英文的，讲 Solid 状态机、Suspense、滚动、字体、时间线稳定性）。
- **新增界面文案必须同时写 `en.ts` 和 `zh.ts`**。`ui/packages/app/AGENTS.md` 里那条「只加英文，翻译另行处理」是 opencode 上游的规矩，不符合本项目：产品界面就是中文的，只加英文等于交付一个中英混排的页面。

## 参考项目

本项目的 UI 客户端、事件模型、时间线投影大量来自 **OpenCode**；后端 agent 循环参考 **coddy-agent**。

```
/home/pinenut/GolandProjects/opencode       # 原版，TypeScript
/home/pinenut/GolandProjects/coddy-agent    # Go 版参考实现
```

对照方式（别整目录读，按符号定位）：

```bash
# 事件发布与字段形状
grep -rn "Step.Streamed\|Step.FirstToken" --include="*.ts" packages/core/src
sed -n '130,180p' packages/core/src/session/runner/publish-stream-event.ts

# 事件 schema（字段类型和语义都在注释里）
sed -n '340,370p' packages/schema/src/session-event.ts

# 回合测量
cat packages/util/src/session-turn.ts
```

经验：**opencode 的注释比代码值钱**，比如 `Step.Streamed` 那条写的是「响应体边界，与工具结算无关」，这正是我们第一次实现时搞错的地方（把 `streamed` 当成 `completed`）。

引用时注意版本差异：opencode 的事件是 durable event store + projector，我们是 `PublishTypedEvent` 直推内存总线 + SQLite 条目。**照语义抄，不要照架构抄。**

## 验证要求

改完不算完，必须**跑起来看到**：

1. Go 改动 → 重新编译 → 重启 `:4007` → `curl /api/info` 200
2. 前端改动 → 不用重启，靠 HMR，但要用真浏览器确认渲染
3. 类型检查（各包都有本地 tsc）：

```bash
zsh -lic 'cd ui/packages/<pkg> && ./node_modules/.bin/tsc --noEmit > /tmp/x.txt 2>&1; grep -c "error TS" /tmp/x.txt'
```

4. 流式/时间线相关改动 → **必须**抓 SSE 并逐帧采样页面，不接受「构建通过」

## 提交约定

- 按功能点拆分，一个提交一件事，不要 `git add -A`
- 格式：`type(scope): 中文描述`，例如 `fix(api): 持久化回合边界标记`
- 提交前对改动的 Go 文件跑 `gofmt -w`
- 不提交 `/tmp/pinecode-run`、`ui/packages/app/dist`、`node_modules`
