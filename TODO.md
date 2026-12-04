# TODO

待办事项。做之前先读 `AGENTS.md`（环境、调试方法、项目坑），这里只记「已知问题 + 验收标准」。

---

## 1. `permission.saved` 没有撤销入口

**现状**

- 契约只有读：`permission.saved.list`（`api/contract/ops_permission.go:52`）
- 实现在 `api/contractimpl/permission.go`：`permissionSavedList`
- 点「始终允许」会往 `permission_saved` 表写一行（项目级，`projectID` 维度）
- **没有删除操作**，也没有对应的 UI

**影响**

用户点错一次「始终允许」，该动作就在这个项目里永久放行了，只能改数据库才能恢复。
验证时留下的一条还在：

```
action=edit  resource=*  projectID=aa38dd6c268d5916a9282d4fd7aff8cdd7f3be29
```

**要做**

1. 契约加 `permission.saved.remove`（例如 `DELETE /api/permission/saved/{id}`），沿用 `opsway` 现有写法
2. `api/contractimpl/permission.go` 实现 handler，删除后不需要发事件（读接口会重新拉）
3. UI：设置里「已保存的权限」列表 + 删除按钮；`ui/packages/app/src/settings/` 下新建
4. 重新生成客户端：`cd ui && pnpm generate`（三步链路见 AGENTS.md）

**验收**

- 点「始终允许」→ `GET /api/permission/saved` 出现一行
- 移除该行 → 再次触发同类工具调用，**应重新询问**
- 没有任何残留的 `permission.reply` 之类路径错误（用 AGENTS.md 里的取值路径扫描法复扫）

---

## 2. Solid 警告：`computations created outside a createRoot or render will never be disposed`

**现状**

控制台反复刷这条警告，栈都指向既有代码，不是最近改动引入的：

| 位置 | 说明 |
|---|---|
| `ui/packages/app/src/shell/titlebar/tab-strip.tsx:177` | `dragging` —— 在 `onPointerMove` 事件处理器里建 memo |
| `ui/packages/app/src/shell/titlebar/tab-strip.tsx:273` | `active` —— 在事件回调里建 memo |
| `ui/packages/app/src/runtime/plugin/host.tsx:967,1006` | `createRenderEffect` / `createMemo` 在 `untrack` 的异步链里建 |
| `ui/packages/app/src/runtime/plugin/stores.ts:284` | 被 host.tsx 的 `prepare` 调用 |
| `ui/packages/app/src/shell/commands/dialog.tsx:317-319` | `memo` 建在 `children` 的计算中 |

**影响**

- 这些 memo **永远不会被释放**，长会话里持续增长（内存泄漏，不只是噪音）
- 更麻烦的是它会淹没真实错误：这次 `api.permission.reply is not a function` 就混在这堆警告里

**要做**

按 AGENTS.md 里「State Machines」的思路改：**memo 只在组件作用域内创建一次**，事件处理器里改为写 signal，由预先建好的 memo 去读。
实在需要在回调用局部响应式的，用 `createRoot` 包起来并在 `onCleanup` 里 `dispose()`。

**验收**

- 拖动标签、切换对话、开合对话框，控制台**不再出现**该警告
- 检查一遍没有新增的未释放计算（可用 Chrome 的 Performance/Memory 面板，或连续操作后看 heap 是否单调增长）

---

## 顺带记录（不一定要做）

- `read` 工具读图片时走 `Env.AttachImage`，我们这里是 `nil`，所以图片按二进制拒绝。要支持多模态，需要把图片放进 `AgentToolResult.Content` 的 `ImageContent`，这块要动契约与客户端渲染。
- shell 只实现了前台执行；`bgtask` 那套后台作业、进程组回收没有移植。
- `todo/plan` 系列工具依赖 ACP 的计划推送通道，属于计划面板的活，未移植。
