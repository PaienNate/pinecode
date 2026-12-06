# reference / flag / job：原版（opencode）实现参考

本文记录 `/home/pinenut/GolandProjects/opencode` 里这三个接口的**完整原版实现**，供 PineCode 后续从「空 200」升级为真实实现时对照。

PineCode 现状：三个 op 在 `api/contractimpl/boot.go` 的 dispatcher 里返回 `nil, nil`（200 空 body），契约类型在 `api/contract/schemas.go`、`api/contract/ops_*.go`。原版是 Effect-TS + Drizzle(SQLite) + HttpApi 架构，下面按「协议契约 → 处理函数 → 核心服务 → schema/配置」分层给出，并在每节末尾给出**移植要点**。

> 源码路径前缀均为 `packages/`，行号对应当前 checkout。

---

## 0. 三个接口的总体定位

| 接口 | 原版 op | 原版返回 | 数据来源 | 前端用途 |
|---|---|---|---|---|
| `GET /api/reference` | `reference.list` | `Location.response(Array<Reference.Info>)` | 配置 `references:` 解析出的本地目录 / git 仓库 | 输入框 `@` 引用列表 |
| `GET /api/experimental/flag` | `experimental.flag.get` | `Location.response(Record<string,boolean>)` | 环境变量 + 配置 + 渠道默认值解析 | 决定 UI 特性（原版只暴露 `full_codemode`） |
| `GET /api/experimental/job` | `experimental.job.list` | `{ data: Array<Job.Info> }` | 进程内任务注册表 + SQLite `job` 表 | 会话「运行中的后台任务」 |

三个都不是「纯静态」：reference 依赖配置，flag 依赖配置+环境，job 依赖运行时任务注册表与持久化行。

---

## 1. `reference.list`

### 1.1 协议契约

`packages/protocol/src/groups/reference.ts`（完整）：

```ts
import { Location } from "@opencode/schema/location"
import { Reference } from "@opencode/schema/reference"
import { Schema, Struct } from "effect"
import { HttpApiEndpoint, HttpApiGroup, OpenApi } from "effect/http-api"
import { LocationQuery, locationQueryOpenApi } from "./location.js"

const PublicLocalSource = Schema.Struct(Struct.omit(Reference.LocalSource.fields, ["description", "hidden"])).annotate({
  identifier: "Reference.LocalSource",
})
const PublicGitSource = Schema.Struct(Struct.omit(Reference.GitSource.fields, ["description", "hidden"])).annotate({
  identifier: "Reference.GitSource",
})
const PublicSource = Schema.Union([PublicLocalSource, PublicGitSource])
  .pipe(Schema.toTaggedUnion("type"))
  .annotate({ identifier: "Reference.Source" })

const PublicInfo = Schema.Struct({
  ...Struct.omit(Reference.Info.fields, ["source"]),
  source: PublicSource,
}).annotate({ identifier: "Reference.Info" })

export const ReferenceGroup = HttpApiGroup.make("server.reference")
  .add(
    HttpApiEndpoint.get("reference.list", "/api/reference", {
      query: LocationQuery,
      success: Location.response(Schema.Array(PublicInfo)),
    })
      .annotateMerge(locationQueryOpenApi)
      .annotateMerge(
        OpenApi.annotations({
          identifier: "reference.list",
          summary: "List references",
          description: "List references available in the requested location.",
        }),
      ),
  )
  .annotateMerge(
    OpenApi.annotations({
      title: "reference",
      description: "Location-scoped project references.",
    }),
  )
```

要点：**线上形状**把 source 里的 `description`/`hidden` 从 source 层删掉（只留在 `Info` 顶层），`source` 是 `type: "local" | "git"` 的 tagged union。

### 1.2 处理函数

`packages/server/src/handlers/reference.ts`（完整）：

```ts
import { Reference } from "@opencode/core/reference"
import { HttpApiBuilder } from "effect/http-api"
import { Api } from "../api"
import { response } from "../location"

export const ReferenceHandler = HttpApiBuilder.group(Api, "server.reference", (handlers) =>
  handlers.handle("reference.list", () => response(Reference.Service.use((reference) => reference.list()))),
)
```

`response()` 是 `packages/server/src/location.ts` 里的信封包装（返回 `{ location, data }`）：

```ts
export function response<A, E, R>(data: Effect.Effect<A, E, R>) {
  return Effect.gen(function* () {
    const location = yield* Location.Service
    return {
      location: new Location.Info({ directory: location.directory, project: location.project }),
      data: yield* data,
    }
  })
}
```

### 1.3 核心服务

`packages/core/src/reference.ts`（完整，核心是 `list()` 的构造与 git 物化/轮询）：

```ts
export * as Reference from "./reference.js"

import { makeLocationNode } from "@opencode/util/effect/app-node"
import { Context, Effect, FiberHandle, Layer, Scope, Semaphore } from "effect"
import { Reference } from "@opencode/schema/reference"
import { Global } from "@opencode/util/global"
import { Bus } from "./bus.js"
import { Repository } from "./repository.js"
import { RepositoryCache } from "./repository-cache.js"
import { AbsolutePath } from "./schema.js"
import { State } from "./state.js"

export const LocalSource = Reference.LocalSource
export type LocalSource = Reference.LocalSource
export const GitSource = Reference.GitSource
export type GitSource = Reference.GitSource
export const Source = Reference.Source
export type Source = Reference.Source
export { Event } from "@opencode/schema/reference"
export const Info = Reference.Info
export type Info = Reference.Info

type Data = { sources: Map<string, Source> }

type Editor = {
  add(name: string, source: Source): void
  remove(name: string): void
  list(): readonly [string, Source][]
  get(name: string): Source | undefined
}

export interface Interface extends State.Transformable<Editor> {
  readonly list: () => Effect.Effect<Info[]>
}

export class Service extends Context.Service<Service, Interface>()("@opencode/Reference") {}

const layer = Layer.effect(
  Service,
  Effect.gen(function* () {
    const global = yield* Global.Service
    const bus = yield* Bus.Service
    const cache = yield* RepositoryCache.Service
    const scope = yield* Scope.Scope
    const list = (data: Data = state.get()): Info[] =>
      Array.from(data.sources).flatMap(([name, source]) => {
        const info = {
          name,
          source,
          ...(source.description === undefined ? {} : { description: source.description }),
          ...(source.hidden === undefined ? {} : { hidden: source.hidden }),
        }
        if (source.type === "local") return [Info.make({ ...info, path: source.path })]
        const repository = Repository.parse(source.repository)
        if (!repository || !Repository.isRemote(repository)) return []
        if (source.branch) {
          try { Repository.validateBranch(source.branch) } catch { return [] }
        }
        return [
          Info.make({
            ...info,
            path: AbsolutePath.make(Repository.cachePath(global.repos, repository, source.branch)),
          }),
        ]
      })
    const refresh = Effect.fn("Reference.refresh")(function* () {
      yield* Effect.forEach(
        list(),
        (reference) =>
          Effect.gen(function* () {
            if (reference.source.type !== "git") return
            yield* cache.ensure({
              reference: Repository.parseRemote(reference.source.repository),
              branch: reference.source.branch,
              refresh: "daily",
            })
          }).pipe(
            Effect.catchCause((cause) =>
              Effect.logWarning("failed to materialize reference", { name: reference.name, cause }),
            ),
          ),
        { concurrency: 4, discard: true },
      )
    })
    // Check independently of session activity while Git references exist; the shared cache throttles Git work daily.
    const polling = yield* FiberHandle.make<void, never>()
    const pollingLock = Semaphore.makeUnsafe(1)
    const syncPolling = pollingLock.withPermit(
      Effect.suspend(() =>
        list().some((reference) => reference.source.type === "git")
          ? FiberHandle.run(polling, Effect.sleep("1 hour").pipe(Effect.andThen(refresh()), Effect.forever), {
              onlyIfMissing: true,
            })
          : FiberHandle.clear(polling),
      ),
    )

    const state = State.create<Data, Editor>({
      name: "reference",
      initial: () => ({ sources: new Map() }),
      editor: (editor) => ({
        add: (name, source) => editor.sources.set(name, source),
        remove: (name) => editor.sources.delete(name),
        list: () => Array.from(editor.sources),
        get: (name) => editor.sources.get(name),
      }),
      notify: State.changes(list, () =>
        Effect.gen(function* () {
          yield* syncPolling
          yield* refresh().pipe(Effect.forkIn(scope))
          yield* bus.publish(Reference.Event.Updated, {})
        }),
      ),
    })

    return Service.of({
      transform: state.transform,
      reload: state.reload,
      list: Effect.fn("Reference.list")(function* () {
        return list()
      }),
    })
  }),
)

export const node = makeLocationNode({
  service: Service,
  layer,
  deps: [Global.node, Bus.node, RepositoryCache.node],
})
```

关键行为：
- `list()` 对 `local` 源直接给出 `path`；对 `git` 源解析 repository，非远端或 branch 非法则**跳过**，合法则给出**缓存路径** `Repository.cachePath(global.repos, repository, source.branch)`。
- 存在 git 源时起一个 **1 小时**轮询把远端仓库物化到本地缓存（`RepositoryCache.ensure`，daily 节流）。
- 源变化时 `bus.publish(Reference.Event.Updated, {})`，前端据此刷新。

### 1.4 源从哪来：配置插件

reference 的 `sources` 不是用户直接调的，而是**由配置里的 `references:` 键解析而来**：`packages/core/src/config/plugin/reference.ts`（完整）：

```ts
export const Plugin = define({
  id: "opencode.config.reference",
  effect: Effect.fn(function* (ctx) {
    const config = yield* Config.Service
    const location = yield* Location.Service
    const global = yield* Global.Service
    const loaded = yield* ConfigEntryObserver.observe(config, ctx.event, ctx.reference.reload())
    yield* ctx.reference.transform((editor) => {
      for (const doc of loaded.entries.filter((entry): entry is Document => entry.type === "document")) {
        const directory = doc.path ? path.dirname(doc.path) : location.directory
        for (const [name, entry] of Object.entries(doc.info.references ?? {})) {
          if (!validAlias(name)) continue
          const description = typeof entry === "string" ? undefined : entry.description
          const hidden = typeof entry === "string" ? undefined : entry.hidden
          editor.add(
            name,
            local(entry)
              ? Reference.LocalSource.make({
                  type: "local",
                  path: AbsolutePath.make(localPath(directory, global.home, typeof entry === "string" ? entry : entry.path)),
                  ...(description === undefined ? {} : { description }),
                  ...(hidden === undefined ? {} : { hidden }),
                })
              : Reference.GitSource.make({
                  type: "git",
                  repository: typeof entry === "string" ? entry : entry.repository,
                  ...(entry.branch === undefined ? {} : { branch: entry.branch }),
                  ...(description === undefined ? {} : { description }),
                  ...(hidden === undefined ? {} : { hidden }),
                }),
          )
        }
      }
    })
  }),
})

function validAlias(name: string) { return name.length > 0 && !/[\/\s`,]/.test(name) }
function local(entry: ConfigReference.Entry): entry is string | ConfigReference.Local {
  return typeof entry === "string"
    ? entry.startsWith(".") || entry.startsWith("/") || entry.startsWith("~")
    : "path" in entry
}
function localPath(directory: string, home: string, value: string) {
  if (value.startsWith("~/")) return path.join(home, value.slice(2))
  return path.isAbsolute(value) ? value : path.resolve(directory, value)
}
```

配置 schema：`packages/schema/src/config/reference.ts`（`Entry` 为 `string | {repository,branch?,...} | {path,...}`）与 `packages/schema/src/config.ts:104` 的 `references: ConfigReference.Info`。即配置形如：

```jsonc
{ "references": { "docs": "/abs/docs", "lib": { "repository": "https://…/lib.git", "branch": "main" } } }
```

### 1.5 数据 schema

`packages/schema/src/reference.ts`（完整）：`LocalSource`、`GitSource`、`Source`(tagged union)、`Info`，以及 `reference.updated` 事件。

### 1.6 移植要点

1. 契约已存在，PineCode 的 `ReferenceInfo` 需确认与 `Info` 一致（`name`/`path`/`description?`/`hidden?`/`source`）。
2. 最小可用版：从配置读 `references:` → 建内存 map → `list()` 映射为 `Info`。**git 源可以先只做 local**，git 物化/轮询可后补。
3. 需要新增：配置项 `references`（PineCode 的 config）、一个 reference store（进程内 map 即可）、`list` handler 注入。
4. 事件 `reference.updated` 可选，前端 `@` 列表是每次读 store，不强制需要 SSE。

---

## 2. `experimental.flag.get`

### 2.1 协议契约

`packages/protocol/src/groups/flag.ts`（完整）：

```ts
import { Location } from "@opencode/schema/location"
import { Schema } from "effect"
import { HttpApiEndpoint, HttpApiGroup, OpenApi } from "effect/http-api"
import { LocationQuery, locationQueryOpenApi } from "./location.js"

export const FlagGroup = HttpApiGroup.make("server.flag")
  .add(
    HttpApiEndpoint.get("experimental.flag.get", "/api/experimental/flag", {
      query: LocationQuery,
      success: Location.response(Schema.Record(Schema.String, Schema.Boolean)),
    })
      .annotateMerge(locationQueryOpenApi)
      .annotateMerge(
        OpenApi.annotations({
          identifier: "experimental.flag.get",
          summary: "Get feature flags",
          description:
            "Experimental. Return the resolved feature flags the location's clients may act on, keyed by flag name. Flags not listed are off.",
        }),
      ),
  )
  .annotateMerge(OpenApi.annotations({ title: "flag", description: "Experimental feature flag routes." }))
```

### 2.2 处理函数

`packages/server/src/handlers/flag.ts`（完整）——**只返回 `ConfigFlag.ui` 里列出的键**（原版就一个 `full_codemode`）：

```ts
import { Flag } from "@opencode/core/flag"
import { ConfigFlag } from "@opencode/schema/config/flag"
import { Effect } from "effect"
import { HttpApiBuilder } from "effect/http-api"
import { Api } from "../api"
import { response } from "../location"

export const FlagHandler = HttpApiBuilder.group(Api, "server.flag", (handlers) =>
  Effect.gen(function* () {
    return handlers.handle(
      "experimental.flag.get",
      Effect.fn("server.flag.get")(function* () {
        const flags = yield* Flag.Service
        return yield* response(
          flags.all.pipe(Effect.map((all) => Object.fromEntries(ConfigFlag.ui.map((key) => [key, all[key].enabled])))),
        )
      }),
    )
  }),
)
```

### 2.3 核心服务与解析

`packages/core/flag.ts`（完整）提供 `all` / `enabled` / `current` / `changes`；`packages/core/flag/resolve.ts`（完整）是**纯函数**解析器，优先级为 `OPENCODE_FLAGS` 环境变量 → 配置 `experimental.<key>` → `all_flags` → 渠道默认（local/dev 开、release 关）；`localOnly` 与 `optInOnly` 有特殊规则。

`packages/schema/src/config/flag.ts`（完整）是注册表：

```ts
export const registry = {
  todo: "…", media_blob: "…", artifacts: "…", console_watches: "…", model_speeds: "…",
  full_codemode: "…", codemode_agents: "…", machines: "…", home_memory: "…",
  project_overlay: "…", opencode_api: "…", mcp_skills: "…", compaction_jobs: "…",
  sqlite_fts: "…", google_ai_plan: "…", browser_stream_tunnel: "…",
} as const satisfies Record<string, string>
export type Key = keyof typeof registry
/** 服务端在此接口暴露给客户端的键。 */
export const ui: readonly Key[] = ["full_codemode"]
export const optInOnly: ReadonlySet<Key> = new Set(["todo"])
export const localOnly: ReadonlySet<Key> = new Set(["opencode_api", "google_ai_plan"])
export const wildcard = "all"
```

`resolve()` 关键片段（环境变量解析 + 优先级）：

```ts
export function resolve(input: { entries: readonly Entry[]; channel: string; overrides?: string }) {
  const env = new Map(
    (input.overrides ?? "").split(",").map((i) => i.trim()).filter(Boolean)
      .map((i): [string, boolean] => (i.startsWith("-") ? [i.slice(1), false] : [i, true])),
  )
  const all = env.get(ConfigFlag.wildcard) === true
  const experimental = input.entries.findLast(
    (e): e is Document => e.type === "document" && e.info.experimental !== undefined,
  )?.info.experimental
  const allFlags = input.entries.findLast(
    (e): e is Document => e.type === "document" && e.info.experimental?.all_flags !== undefined,
  )?.info.experimental?.all_flags === true
  return Record.map(ConfigFlag.registry, (_, key): State => {
    if (ConfigFlag.localOnly.has(key) && !onByDefault(input.channel)) return { enabled: false, source: "default" }
    const optInOnly = ConfigFlag.optInOnly.has(key)
    const override = env.get(key) ?? (all && !optInOnly ? true : undefined)
    const configured = experimental?.[key] ?? (allFlags && !optInOnly ? true : undefined)
    const [enabled, source] = override !== undefined ? [override, "env"]
      : configured !== undefined ? [configured, "config"]
      : [!optInOnly && onByDefault(input.channel), "default"]
    return { enabled, source }
  })
}
```

### 2.4 移植要点

1. 这是**最容易实现**的一个：PineCode 只需一个注册表（键→bool）+ 解析函数 + handler 返回 `Record<string,boolean>`。
2. 原版暴露给前端的只有 `full_codemode`。PineCode 若只服务自身 UI，最小可只返回 `{"full_codemode": <bool>}`。
3. 解析优先级：环境（如 `PINECODE_FLAGS`）→ 配置 `experimental.<key>` → 默认。若不想做环境/配置，可先**硬编码默认 false**，再逐步接配置。
4. PineCode 的 `ExperimentalFlagGetResponseBody.Data` 是 `map[string]bool`，形状已对齐。

---

## 3. `experimental.job.list`（+ `job.cancel`）

### 3.1 协议契约

`packages/protocol/src/groups/job.ts`（完整）：

```ts
const BooleanFromString = Schema.Literals(["true", "false"]).pipe(
  Schema.decodeTo(Schema.Boolean, {
    decode: SchemaGetter.transform((value) => value === "true"),
    encode: SchemaGetter.transform((value): "true" | "false" => (value ? "true" : "false")),
  }),
)

export const ListQuery = Schema.Struct({
  sessionID: Schema.optional(Session.ID),
  kind: Schema.optional(Job.Kind),
  status: Schema.optional(Job.Status),
  descendants: Schema.optional(BooleanFromString),
}).annotate({ identifier: "Job.ListQuery" })

export const JobEndpoints = [
  HttpApiEndpoint.get("job.list", "/api/experimental/job", {
    query: ListQuery,
    success: Schema.Struct({ data: Schema.Array(Job.Info) }),
    error: [InvalidRequestError, SessionNotFoundError],
  }).annotateMerge(OpenApi.annotations({ identifier: "experimental.job.list", /* … */ })),
  HttpApiEndpoint.post("job.cancel", "/api/experimental/job/:id/cancel", {
    params: { id: Schema.String },
    success: HttpApiSchema.NoContent,
  }).annotateMerge(OpenApi.annotations({ identifier: "experimental.job.cancel", /* … */ })),
] as const
```

### 3.2 处理函数

`packages/server/src/handlers/job.ts`（完整）——先校验 session 存在，再委托 `SessionBackground.list`：

```ts
import { Job } from "@opencode/core/job"
import { Session } from "@opencode/core/session"
import { SessionBackground } from "@opencode/core/session/background"
import type { ListQuery } from "@opencode/protocol/groups/job"
import { Effect, Option } from "effect"
import { missingSession } from "./session-error"

export const makeJob = Effect.gen(function* () {
  const jobs = yield* Job.Service
  const sessions = yield* Session.Service
  const lookup = {
    get: (sessionID: Session.ID) => sessions.get(sessionID).pipe(Effect.option, Effect.map(Option.getOrUndefined)),
  }
  return {
    list: Effect.fn("JobHandler.list")(function* (query: ListQuery) {
      if (query.sessionID !== undefined) {
        yield* sessions.get(query.sessionID).pipe(Effect.catchTag("Session.NotFoundError", missingSession))
      }
      return { data: yield* SessionBackground.list(jobs, lookup, query) }
    }),
    cancel: Effect.fn("JobHandler.cancel")(function* (id: string) {
      yield* jobs.cancel(id)
    }),
  }
})
```

### 3.3 过滤逻辑

`packages/core/src/session/background.ts` 的 `list()`：按 `kind`/`status` 过滤，再按 `sessionID`（`descendants` 时沿 parent 链向上匹配）过滤。

### 3.4 核心服务（数据源）

`packages/core/src/job.ts` 是**进程内任务注册表 + SQLite `job` 表**：`start/wait/block/background/cancel/…`，其中：
- `backgroundJobs` = `JobList.read(db, state.jobs)`：读持久行 + 合并内存活跃任务，产出 `Job.Info[]`。
- 任务状态变化时 `bus.publish(Event.Updated, { info })` → SSE `experimental.job.updated`。

`packages/core/src/job/list.ts`（完整）负责把内存 `Active` 与 SQLite 行合成为 `Job.Info`（含 `shell`/`subagent`/`image`/`video`/`codemode` 五种 kind 的映射，`toItem`）。

### 3.5 数据 schema

`packages/schema/src/job.ts`（完整）：`Kind`(shell|subagent|image|video|codemode)、`Status`(running|completed|error|cancelled)、`Time`、各 kind 的 `Info` 变体、`Info` tagged union，以及 `experimental.job.updated` 事件。

### 3.6 移植要点

1. 依赖面最大：需要一个**任务注册表**（谁在跑后台任务：shell / subagent / image / …）。PineCode 若已有 background 概念，可对接；否则可先返回空数组直到有任务产生。
2. 契约已存在（`JobInfo`、`JobKind`、`JobStatus`）。注意 `descendants=true` 需要 session 父子链查询。
3. 最小可用版：内存 `map[id]JobInfo`，`list` 按 query 过滤；`cancel` 置状态。持久化（SQLite `job` 表）与 SSE `experimental.job.updated` 可后补——但前端 `session/requests/model.ts` **已在监听 `experimental.job.updated`**，要真正驱动 UI 需发该事件。

---

## 4. 相关事件（SSE）

| 事件 | 定义 | 用途 |
|---|---|---|
| `reference.updated` | `packages/schema/src/reference.ts` | reference 源变化时通知前端刷新 `@` 列表 |
| `experimental.job.updated` | `packages/schema/src/job.ts` | 后台任务开始/转后台/结束 |

前端订阅点：`packages/app/src/session/requests/model.ts:181`（job）、以及 reference 相关的 store 读取。

---

## 5. 快速落地建议（按工作量从小到大）

1. **flag**（小）：注册表 + 解析 + 返回 `{full_codemode: bool}`。可先硬编码默认，再接配置。
2. **reference**（中）：配置加 `references:` → 内存 store → `list`。git 源可后置（先只支持 local 路径）。
3. **job**（大）：任务注册表 + `list`/`cancel` + （可选）SQLite 表与 `experimental.job.updated` 事件。

三者都**不需要**改前端——契约与前端调用点都已就绪，后端补实现即可从「空 200」变为真实数据。

---

## 附：本文引用的原版文件清单

```
packages/protocol/src/groups/reference.ts
packages/protocol/src/groups/flag.ts
packages/protocol/src/groups/job.ts
packages/server/src/handlers/reference.ts
packages/server/src/handlers/flag.ts
packages/server/src/handlers/job.ts
packages/server/src/handlers/persistent-pty.ts   # job.list/job.cancel 注册处
packages/server/src/location.ts                  # Location.response 信封
packages/core/src/reference.ts
packages/core/src/reference/instructions.ts
packages/core/src/config/plugin/reference.ts
packages/core/src/flag.ts
packages/core/src/flag/resolve.ts
packages/core/src/job.ts
packages/core/src/job/list.ts
packages/core/src/session/background.ts
packages/schema/src/reference.ts
packages/schema/src/config/reference.ts
packages/schema/src/config/flag.ts
packages/schema/src/job.ts
packages/schema/src/config.ts                    # references 字段
```
