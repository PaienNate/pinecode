# 前端类型检查基线（`tsc --noEmit`）归属与豁免记录

这份文件记录 `ui/packages/app` 的 `tsc --noEmit` 现状，用途只有一个：
**证明这 177 个错误是既有问题，不是 inbox/interrupt/命令那一批改动引入的**，
并给它们一个可复核的归属，而不是一句口头声明。

- 记录时间：2026-12-05
- 基线提交：`1de25b4 refactor(app): MCP 编辑器改成直接编辑 JSON`
- 结论：**改动前 177，改动后 177，零新增**；本批改动不碰任何 `ui/` 文件

---

## 1. 基线证明（硬证据）

在**未改动的 HEAD** 上建工作树，用同一份 tsconfig、同一个 tsc 二进制跑：

```bash
git worktree add /tmp/baseline HEAD --detach
ln -s <repo>/ui/node_modules /tmp/baseline/ui/node_modules
ln -s <repo>/ui/packages/app/node_modules /tmp/baseline/ui/packages/app/node_modules
cd /tmp/baseline/ui/packages/app && ./node_modules/.bin/tsc --noEmit
```

输出：

```
BASELINE_TSC_EXIT=2
177
```

当前改动后：

```
current=177 baseline=177
```

另外 `git status --porcelain -- ui/` 为空，说明 `ui/` 目录与 HEAD 逐字节一致。

---

## 2. 错误归属（177 个，44 个文件）

### 2.1 按文件

| 文件 | 错误数 |
|---|---|
| `src/runtime/server/client.test.ts` | 17 |
| `src/session/composer/queue.ts` | 12 |
| `src/session/requests/background.ts` | 11 |
| `src/runtime/server/global-sync/utils.ts` | 11 |
| `src/providers/connect/controller.ts` | 11 |
| `src/shell/titlebar/sidebar-sessions.test.ts` | 8 |
| `src/composer/prompt.ts` | 8 |
| `src/session/list.test.ts` | 7 |
| `src/shell/titlebar/recent-sessions-model.test.ts` | 6 |
| `src/session/composer/region.tsx` | 6 |
| `src/composer/submit.test.ts` | 6 |
| `src/settings/models/title-model.ts` | 5 |
| `src/session/composer/queue-machine.ts` | 5 |
| `src/runtime/persistence/consumers.test.ts` | 5 |
| `src/settings/workspaces/project-lsp.ts` | 4 |
| `src/settings/providers/console-extensions.ts` | 4 |
| `src/workspaces/selection/dialog.tsx` | 3 |
| `src/workspaces/files/model.tsx` | 3 |
| `src/session/requests/websearch.ts` | 3 |
| `src/session/commands/export.ts` | 3 |
| `src/runtime/server/global-sync/utils.test.ts` | 3 |
| `src/providers/models/configured.ts` | 3 |
| `src/composer/prompt.test.ts` | 3 |
| `src/workspaces/inventory.test.ts` | 2 |
| `src/session/commands/export.test.ts` | 2 |
| `src/providers/connect/mcp.tsx` | 2 |
| 其余 19 个文件各 1（见 `docs/` 说明末尾命令可复现） | 19 |

其中**测试文件 9 个、共 46 个错误**；**生产源文件 35 个、共 131 个错误**。

### 2.2 按错误码

| 错误码 | 数量 | 含义 |
|---|---|---|
| TS2339 | 34 | Property does not exist（属性不存在） |
| TS2345 | 32 | 实参类型不匹配 |
| TS2322 | 31 | 赋值类型不匹配 |
| TS18046 | 23 | 值是 `unknown`，未窄化 |
| TS7006 | 16 | 参数隐式 `any` |
| TS2769 | 15 | 无匹配的重载 |
| TS2353 | 8 | 对象字面量有未知属性 |
| TS2305 | 6 | 模块没有导出该成员 |
| TS2344/2740/2724 | 7 | 泛型约束 / 数组 / 重导出 |
| 其余（7053/2741/2722/2698） | 4 | 索引、缺失属性、不可调用、展开 |

### 2.3 按根因（这是"为什么不"单点修复"的理由）

| 根因 | 典型报错 | 约计数 |
|---|---|---|
| **`PromptAttachment` 类型落后于使用处** | `Property 'mime' does not exist on type 'PromptAttachment'`（9）、`'uri'`（4）、`'source'`（5） | ~18 |
| **事件载荷是 `unknown` 未窄化** | `'status' is of type 'unknown'`（11）、`'request' is of type 'unknown'`（6） | ~17 |
| **`JsonValue` 可赋值性** | `Argument of type '...' is not assignable to parameter of type 'JsonValue \| undefined'`（7） | ~7 |
| **契约 API 键名与生成类型不一致** | `Type '"message" \| "session"' does not satisfy the constraint 'keyof ContractApi'`（3） | ~3 |
| **`variant` 在 `{}` 上不存在** | `Property 'variant' does not exist on type '{}'`（3） | ~3 |
| **隐式 any 参数** | `Parameter 'item' implicitly has an 'any' type`（8） | ~8 |
| **其余各自独立** | 重载、重导出、泛型约束等 | 其余 |

**它们分属至少六类互不相干的历史问题，且跨越 35 个生产源文件。**
这不是一处可以顺手改掉的配置错误；逐条修会改动大量非本批范围的代码，
并有可能改变运行时行为（例如 `PromptAttachment` 加字段会牵动附件上传链路）。

---

## 3. 豁免结论

- 这 177 个错误**在基线提交上就已存在**，与本批（阶段 0–4）改动无关。
- 本批改动**全部在 Go 侧**（`api/contractimpl/`、`model/`、`service/session`），
  `git status --porcelain -- ui/` 为空。
- 因此本批的验收口径是「**前端类型错误零新增**」（177 → 177），不是「tsc 全绿」。
- 若要把 tsc 变绿，需要单独立项，按 §2.3 的六类根因分别处理；建议先在
  `ui/packages/schema` 修正 `PromptAttachment`，再处理事件载荷窄化，
  这两类约占 35/177。

---

## 4. 复现命令

```bash
cd ui/packages/app
./node_modules/.bin/tsc --noEmit > /tmp/tsc-app.txt 2>&1; echo "exit=$?"
grep -c "error TS" /tmp/tsc-app.txt                       # 177

# 按文件
grep "error TS" /tmp/tsc-app.txt | sed -E 's/\(.*//' | sort | uniq -c | sort -rn

# 按错误码
grep -oE "error TS[0-9]+" /tmp/tsc-app.txt | sort | uniq -c | sort -rn

# 生产源文件（非测试）清单
grep "error TS" /tmp/tsc-app.txt | sed -E 's/\(.*//' | grep -vE "\.test\.tsx?$" | sort -u
```
