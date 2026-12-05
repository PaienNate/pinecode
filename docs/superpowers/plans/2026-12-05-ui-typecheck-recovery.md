# 方案：把 UI 的 TypeScript 错误清零

日期：2026-12-05
状态：待确认（未开始改动）
基线：`cd ui/packages/app && tsc --noEmit` → **641 个错误**

## 一句话结论

这不是 641 个独立问题，是 **6 个根因的级联**。其中最大的一块（193 条 `unknown`
传播）很可能主要来自 `packages/client` 那一层缺了 40 个导出——按依赖顺序修，
数量会在中途塌掉一大截，而不是线性减少。

## 基线证据

```
按包           app 331 · session-ui 212 · client 54 · gui-plugins 42 · plugin 2
按错误码       TS2339 176 · TS18046 170 · TS2322 65 · TS2345 41 · TS2305 40 · TS7006 36 …
测试文件内     105
```

`ui/packages/app` 的 tsc 会把 workspace 里被引用的兄弟包一起检查，所以 app 的数字里
有一大半其实属于 `session-ui` / `client`。**逐包归零**是唯一能确认"真修好了"的方式。

## 六个根因

### A. `@opencode/client/promise` 缺 40 个导出（TS2305，40 条）

```
has no exported member 'SessionStatus'     ×6
has no exported member 'ShellOutputInput'  ×5
has no exported member 'FormAnswer'        ×5
has no exported member 'ShellOutputOutput' ×4
… ProjectListOutput / ProviderListOutput / ModelListOutput / SessionStepFailed /
  SessionApi / PluginInfo / JsonValue / FormValue
```

`packages/client/src/promise/index.ts` 是一层**名字投影**（文件里已经写明"app 还在用的
名字，契约的拼法不同"）。它现在只重导出了 `heyapi/types.gen` 和少数别名，这批名字
在契约重写时消失了，调用方还在用。

**修法**：在 facade 里补投影，而不是改调用方——这个文件的职责就是承接拼写差异。
其中 `PluginInfo` 是真删除了（插件退役），调用方必须改。

### B. `PromptAttachment` 三元联合未窄化（29 条直接 + 级联）

`promise/index.ts:44` 定义 `PromptAttachment = PromptFileAttachment | PromptAgentAttachment
| PromptSkillAttachment`，而调用方仍按"扁平对象"访问 `.source` / `.mime` / `.description`。
`PromptFileAttachment` 里这几个字段其实都在（`source: unknown`），但它们不是三个变体
共有的，所以在联合体上不可访问。

**这里有个真实的设计分歧，见下面的决策 1。**

### C. `api.file` 与契约的 `fs` 命名漂移（TS2741，12 条）

契约里是 `fs.read` / `fs.list` / `fs.find`（`api/contract/ops_filesystem.go`），
适配器生成出的命名空间也是 `fs`；但有 12 处调用方期望 `api.file.*`。

**修法**：改调用方（契约已经是权威），或在适配器加别名。倾向改调用方。

### D. `unknown` 传播（TS18046，193 条）

大头。来源有两类：

1. **facade 丢了返回类型**：`mcp.signIn` 返回 `Promise<unknown>`、`provider.list()` 之类
   拿不到类型，于是下游每个属性访问都报 `unknown`。这类会随 A 一起消失。
2. **测试替身**：`submit.test.ts` 里 mock 的函数签名没有返回类型，`request` 成了
   `unknown`。

**修法**：先修 1（随 A 归零），再把测试替身的签名补上真实类型。

### E. 兄弟包的自身漂移（session-ui 212、gui-plugins 42）

其中相当一部分是 A/B 的级联（`session-ui` 里有 `PromptAttachment`、`SessionStatus`）。
剩下的独立问题，例如 `session-diff.ts` 把 `string | undefined` 赋给
`"added" | "deleted" | "modified"`，是契约字面量收窄后调用方没跟上。

### F. 沿袭自上游、与本项目不符的测试（105 条测试错误里的一部分）

例：`runtime/i18n/machine.test.ts` 期望 locale 是 `"de" | "en"`，本项目只有 `"en" | "zh"`。
这类是 opencode 上游留下的用例，本项目的语言集不同。

## 修复顺序（按依赖）

| 阶段 | 范围 | 目标 | 相对工作量 |
|---|---|---|---|
| S0 | 门禁 | 每包一个 tsc 命令 + 基线快照，之后每阶段逐包归零 | 小 |
| S1 | `packages/client` | 补 facade 投影（A）、`PromptAttachment` 决策（B）、mcp/session 状态类型（D-1） | 中 |
| S2 | `packages/session-ui` | 联合体窄化、`SessionStatus`、diff 字面量 | 中 |
| S3 | `packages/gui-plugins`、`plugin` | 各自独立漂移 | 小 |
| S4 | `packages/app` | `api.file`→`fs`、composer 附件、mcp 对话框状态、i18n 词典、settings | 大 |
| S5 | 测试 | 测试替身补类型；F 类判删或改 | 中 |
| S6 | 门禁复跑 | 五包全 0 + `pnpm build` + 浏览器冒烟 | 小 |

S1 是关键：`client` 一归零，S2/S4 的 `unknown` 与缺导出会自己塌掉一大片。
**所以第一阶段的实测降幅要作为是否继续的信号**，而不是闷头做到底。

## 门禁与验证

```bash
# 每阶段（逐包归零）
zsh -lic 'cd ui/packages/client     && ./node_modules/.bin/tsc --noEmit | grep -c "error TS"'
zsh -lic 'cd ui/packages/session-ui && ./node_modules/.bin/tsc --noEmit | grep -c "error TS"'
zsh -lic 'cd ui/packages/gui-plugins&& ./node_modules/.bin/tsc --noEmit | grep -c "error TS"'
zsh -lic 'cd ui/packages/app        && ./node_modules/.bin/tsc --noEmit | grep -c "error TS"'

# 收尾
zsh -lic 'cd ui/packages/app && pnpm build'
```

浏览器冒烟清单（AGENTS.md 要求真浏览器）：设置页能打开 → provider 行能编辑 →
`接口协议` 下拉只对 openai 行可见 → 自定义请求头能存能清 → 建行按 ⟳ 能拉到模型 →
会话能发一条消息并流式返回。

## 禁止事项（写进门禁）

- 不用 `as any`、`@ts-ignore`、`@ts-expect-error` 换绿。
- 不顺手改运行时行为：这是"修类型"，行为变化要单独提交并说明。
- 不为过类型删功能。`PluginInfo` 这类真删除的，改调用方。

## 需要你定的三个决策

1. **`PromptAttachment` 怎么办**（影响最大）
   - (a) **保持三元联合**，在调用点窄化，并加两个判别辅助（`isFileAttachment()` 等）。
     类型安全，但 ~29 处要逐个判断，且可能暴露"某处其实拿不到 mime"的真实缺口。
   - (b) **投影成共享扁平形状**（在 facade 里把三个变体并成一个带 `kind` 的对象）。
     改动小、调用方几乎不用动，但把"附件可能是 agent/skill"这件事降级成运行时判断。
   我倾向 (a)：联合体是这个设计里唯一防止"把 agent 当文件处理"的东西。

2. **`api.file` → `api.fs`** 改调用点（12 处）还是适配器加别名？倾向改调用点，契约是权威。

3. **F 类测试**（上游遗留、与本项目不符）删还是改成项目实际？倾向删，删时在提交里点名。

## 备选方案（如果你不想现在清 641 条）

**棘轮门禁**：不追求归零，而是加一个"不许变多"的检查——记录当前每包错误数，
CI 里超过基线就失败。这样现在能冻结住、以后逐包递减，不用一次性投入。

两条路的取舍：清零要 3–4 个工作日的集中投入（我的估算，S1 的实测降幅出来后才准）；
棘轮是半小时的事，但会把这 641 条长期留在仓库里，且 IDE 里持续噪音。

## 不在本方案内

- 新增功能、改文案、调样式。
- `pnpm generate` 的重跑（已经做过，生成物与契约一致）。
- 后端任何改动。
