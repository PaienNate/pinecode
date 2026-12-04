# 裁剪清单

从 `anomalyco/opencode`（HEAD `793fe4fd05`）抽取时做过的每一处改动。

---

## 1. 复制了哪些包

依赖闭包（`@opencode/app` 的 import 图 + workspace 解析要求）：

```
app  ui  session-ui  client  schema  protocol  util
gui-plugins  plugin  plugin-browser  patchmark
theme  ai  httpapi-codegen  http-recorder   ← 仅为满足依赖解析，不进浏览器包
desktop/icons                                ← 只复制 4 个图标文件
```

**没有**复制：`core`、`server`、`sdk`、`cli`、`tui`、`desktop`（除图标）、
`locale`、`effect-drizzle-sqlite`、`mermaid` 等约 30 个包。

### 新增的根配置

| 文件 | 说明 |
|---|---|
| `package.json` | 新的 workspace 根，保留了上游的 64 条 `catalog:` 版本锁定 |
| `tsconfig.json` | 复制上游（`extends @tsconfig/bun`） |
| `bunfig.toml` | 精简：去掉 `minimumReleaseAge`（离线构建友好） |

### 为什么留着 `ai` / `theme` / `httpapi-codegen` / `http-recorder`

不是运行时需要，而是 `bun install` 的 workspace 解析要求：

- `@opencode/ai` ← `plugin` 的 dependency（实际只被 `plugin/promise/session.ts`
  以 `import type` 引用，不进构建）
- `@opencode/theme` ← `plugin` 的 peer/dependency（同上，只 type-only）
- `@opencode/httpapi-codegen` ← `client` 的 devDependency（重新生成 client 用）
- `@opencode/http-recorder` ← `ai` 的 devDependency

`ai/test` 已删除（21 MB），`ai/src` 保留（2.3 MB，编译期不可达）。

---

## 2. i18n：65 种语言 → 2 种

**删除 122 个语言文件**：

- `packages/app/src/runtime/i18n/`：63 → 2（`en.ts`、`zh.ts`）
- `packages/ui/src/i18n/`：62 → 2（`en.ts`、`zh.ts`）

**改动的源码**：

### `packages/app/src/runtime/i18n/desktop-native.ts`

```diff
-export const DESKTOP_NATIVE_LOCALES = ["en","zh","zht","ko", … 65 项] as const
+export const DESKTOP_NATIVE_LOCALES = ["en", "zh"] as const

-export const DESKTOP_NATIVE_LABELS = { en:"English", zh:"简体中文", zht:"繁體中文", … }
+export const DESKTOP_NATIVE_LABELS = { en: "English", zh: "简体中文" }

-export const DESKTOP_NATIVE_LOCALE_TAGS = { en:"en", zh:"zh-Hans", zht:"zh-Hant", … }
+export const DESKTOP_NATIVE_LOCALE_TAGS = { en: "en", zh: "zh-Hans" }

-const detectDesktopNativeLocale = … {
-    if (["no", "nb", "nn"].includes(source.language)) return "no"
+const detectDesktopNativeLocale = … {   // "no" 不再是合法 Locale，移除该特判
```

### `packages/app/src/runtime/i18n/language.tsx`

`loaders` 从 63 项裁剪到 1 项：

```ts
const loaders: Record<Exclude<Locale, "en">, () => Promise<Dictionary>> = {
  zh: () => merge(import("@/runtime/i18n/zh"), import("@opencode/ui/i18n/zh")),
}
```

> `Locale = DesktopNativeLocale`，所以裁剪 `DESKTOP_NATIVE_LOCALES` 自动收紧了类型，
> `loaders` 少一项就是编译错误——两者必须同步改。

### 未改动（保留原样，无害）

- `en.ts` / `zh.ts` 里的 `voice.*`、`automations.*` 等翻译键：仍是普通字符串，
  不引用任何已删代码。想进一步瘦身可以批量删掉这些键。

---

## 3. 移除 voice（语音通话）

**删除**：`packages/app/src/voice/`（34 个文件，6018 行）

**改动**：

### `packages/app/src/app.tsx`

```diff
-import { VoiceProvider } from "@/voice/context"
-import { VoiceOverlay } from "@/voice/composer"

-              <VoiceProvider>
-                {props.children}
-                {rootProps.children}
-                <VoiceOverlay />
-              </VoiceProvider>
+              {props.children}
+              {rootProps.children}
```

### `packages/app/src/session/composer/region.tsx`

```diff
-import { VoiceComposer } from "@/voice/composer"

-                <VoiceComposer session={props.session.data.info()}>
-                  <Composer … />
-                </VoiceComposer>
+                <Composer … />
```

### 注意：这两处**没有**删

- `packages/app/src/session/timeline/voice-delegation.ts` — 解析 iOS 端发来的
  「Voice delegation.」提示词格式，属于**消息渲染**，与会话内容显示有关。
- `experimental.voice.models` / `experimental.voice.session` 两个 API 操作 —
  在 `openapi.json` 里保留（前端仍引用其类型）。

---

## 4. 移除 automations（定时自动化）

**删除**：`packages/app/src/automations/`（8 个文件，1335 行）

**改动**：`packages/app/src/shell/routes/routes.tsx`

```diff
-import { AutomationSourceProvider } from "@/automations/source"
-const AutomationsScreen = lazy(() => import("@/automations/route").then(…))
-  if (pathname === "/automations") return AutomationsScreen.preload()…
-      <Route path="/automations" component={AutomationsScreen} />
-            <AutomationSourceProvider>
-              <Shell>{props.children}</Shell>
-            </AutomationSourceProvider>
+              <Shell>{props.children}</Shell>
```

---

## 5. 移除 lab（组件工坊）

**删除**：

- `packages/app/src/lab/`（13 个文件，5879 行）
- **51 个 `*.lab.tsx` 文件**（散落在 settings / session / usage / providers /
  workspaces / new-session / home 等目录）
- `packages/app/src/shell/titlebar/navigation-lab.tsx`（无人引用，且依赖已删的 `@/lab`）

**改动**：`packages/app/src/shell/routes/routes.tsx`

```diff
-// The dev server and Beta only. …
-const Lab = import.meta.env.DEV || … === "beta" ? lazy(() => import("@/lab/lab")) : undefined
-      {Lab && <Route path="/components" component={Lab} />}
```

> 说明：lab 在上游**本来就只在 DEV/Beta 构建里存在**，生产构建中 `Lab` 是
> `undefined`。所以这一步对产物体积影响很小，主要是**减少源码噪音和依赖**。

---

## 6. 保留 usage（用量看板）

`packages/app/src/usage/` 完整保留（11 个文件，1722 行），
其依赖的 `experimental.usage.limits` 操作也保留在 `openapi.json` 里。

---

## 7. 构建期额外复制

`packages/app/vite.icons.ts` 会读取 `../desktop/icons/<channel>/` 下的 4 个文件，
所以要补：

```
packages/desktop/icons/{dev,beta,prod}/{icon.ico, icon.png,
  ios/AppIcon-60x60@3x.png, android/mipmap-xxxhdpi/ic_launcher.png}
```

共 12 个文件、980 KB（上游整个 `desktop/icons` 有 9 MB，只取了必需的）。

---

## 8. openapi.json 裁剪

上游 `packages/protocol/openapi.json`：

| | 上游 | 本项目根 `openapi.json` |
|---|---:|---:|
| 路径 | 163 | 95 |
| 操作 | 202 | **108** |
| schema | 577 | **333** |
| 事件类型 | 101 | **37** |
| 体积 | 1.0 MB | 0.58 MB |

### 方法

1. 从生成客户端（`packages/client/src/promise/generated/client.ts`）解析
   `命名空间.方法 → HTTP verb + path` 映射（共 **181** 条唯一路由）。
2. 用 `openapi.json` 的 path 反查 `operationId`。
   注意两处命名差异：客户端 `file.*` ↔ spec `fs.*`；spec 里 `fs.read` 的路径是
   `/api/fs/read/*`（通配符），需归一到 `{}` 才能匹配。
3. 扫描前端源码里是否出现 `命名空间.方法(`，**先把空白归一化**再匹配。
   源码大量跨行书写（`serverSDK.api.session\n  .fork(...)`），不归一化会漏掉。
4. **计入废弃别名**：`client.ts` 尾部有一批别名（`session.export` →
   `experimental.session.export` 等 20 条），调用别名等同调用目标接口。
5. 事件字面量**只从真正的 UI 包取**（app / ui / session-ui / gui-plugins /
   plugin / plugin-browser / util），**必须排除 `packages/client`**——它的
   生成类型里声明了全部 101 个事件，算进去会导致误判为「全部使用」。
6. 强制保留 `server.connected`（客户端硬性要求，SSE 首帧校验）。
7. `V2Event` 联合类型只保留命中的事件分支。
8. 从保留的 paths 出发做 `$ref` 传递闭包，丢弃不可达的 schema。

### 判定结果

| | 数量 |
|---|---:|
| client 可调用方法 | 181 |
| **UI 实际调用** | **108** |
| UI 从不调用的死接口 | 73 |

### 验证

- JSON 合法
- **0 个悬空 `$ref`**
- 31 个关键接口齐全（含 `session.fork`、`session.inbox.update`、`session.generate`、
  `vcs.branch.list`、`worktree.refresh`、`permission.request.list`、
  `integration.command.status`、`experimental.skill.file` 等易漏项）

### 已知的确认项

- **`pty.*`（7 个操作）已确认用不到** —— 终端走的是 `experimental.persistentPty.*`。
- 已移除的死接口包括：`experimental.{artifacts,automation,blob,space,machine,push,voice}`、
  `credential.*`、`debug.location.*`、`migration`、`permission.saved.update/remove`、
  `plugin.gui`、`provider.get`、`agent.get`、`shell.create`、`websearch.query`、
  `model.default`、`vcs.base`、`session.context/environment/synthetic/switchAgent` 等。

> **重要**：`openapi.json` 是「UI 实际调用面」，不是「客户端全部能力」。
> 若后端按 `client.ts` 的 181 个去补，会多写 73 个 UI 永远不会请求的接口。

---

## 9. 清理

| 删除 | 大小 |
|---|---:|
| `packages/ai/test` | 21 MB |
| `packages/app/e2e` | 2.2 MB |
| `packages/app/component-tests` | 692 KB |
| `packages/app/test-browser` | 520 KB |
| `packages/app/perf` | 196 KB |
| `packages/ai/example` | 16 KB |

---

## 10. 仍然可以继续裁的（本次未做）

| 目标 | 预计收益 | 风险 |
|---|---|---|
| `gui-plugins/microsoft-office`（docx/pptx/xlsx + wasm + 字体） | 很大（约 52 MB 按需资源） | 砍掉后无法预览 Office 文件 |
| `ghostty-web`（终端模拟器，WASM） | 1.4 MB chunk | 砍掉后没有终端 |
| shiki 语言包（每个语言一个 chunk，几百个） | 很大 | 砍掉后少数语言没有高亮 |
| `.map` sourcemap（构建产物） | 62 MB | 丢掉调试信息 |
| `en.ts`/`zh.ts` 里 voice/automations 的翻译键 | 少量 | 无 |
| `ai/src`、`theme`、`http-recorder` | 2.6 MB | 可能破坏 workspace 解析 |

---

## 11. 踩过的坑（供复现参考）

1. **Node 版本必须 ≥ 20** —— rolldown 用到 `node:util.styleText`，
   node 18 直接崩。用 node 24 即可，**不需要 bun**。
   （若用 bun，必须 `bun --bun run build`，否则 vite 会退回系统 node。）
2. **`catalog:` 是 bun 专有协议**（本项目 145 处）——从 `package.json` 的
   `workspaces.catalog` 搬到 `pnpm-workspace.yaml` 的 `catalog:` 后，pnpm 才能装。
   另需删掉 `package.json` 里的 `"packageManager": "bun@1.4.4"`，否则 pnpm 直接拒绝。
3. **github.com:443 不可达**（本机环境）——`bun.sh` 的安装脚本从 GitHub 下载会失败。
   改从 npm registry 拉 `@oven/bun-linux-x64@1.4.4` 的 tarball 安装。
   `ghostty-web` 这个 `github:` 依赖反而安装成功了（bun 走的是别的通道）。
4. **`vite.icons` 依赖 `packages/desktop/icons`** —— 不补会构建失败。
5. **`desktop-native.ts` 的 `["no","nb","nn"] → "no"` 特判** —— 裁剪 Locale 后
   返回值不再是合法类型，必须一起删。
6. **`region.tsx` 的重复导入** —— 把 `VoiceComposer` 那行替换成
   `SessionFreeLimitPanel` 会与第 42 行重复导入，直接编译失败。
